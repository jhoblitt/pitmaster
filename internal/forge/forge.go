// Package forge answers what GitHub says about merged pull requests.
//
// It is the gh-backed half of task.PRLookup, and it is a package of its own
// because the task package shells out to nothing and requires no network to
// read state or decide a gate (reconcile.go, PRLookup). Everything that knows
// the forge exists is here.
//
// PRLookup's contract is that both methods answer for a pull request's body AS
// IT STOOD AT MERGE, so that an edit to a merged pull request cannot mint a
// shipment. GitHub serves the body as it stands now and no earlier revision of
// it, so this lookup leaves task.PR.Body EMPTY: it has no body at merge to
// carry, and a body read later handed on as that one is the exact claim the
// contract forbids.
//
// What it carries instead is task.PR.Edited, which is what task.Sync reads in
// Body's place. The query asks for lastEditedAt -- the one field this needs
// and gh's pull-request JSON does not have -- and reports it as the pair
// task.Edit is, so that "this body has never been edited" and "this lookup
// never asked" cannot arrive as one answer. editOf is where that distinction
// is kept, and task.Edit is where the reason for it is written.
//
// The refusal itself is NOT here. task.Sync is the only writer of a shipment,
// so the rule that an edit after a merge mints none lives there, where every
// lookup meets it rather than only this one. What this package adds is the
// signal: EditedAfterMerge names the pull requests whose bodies moved after
// they merged, so a reader is told which ones they were instead of meeting one
// refusal at a time.
package forge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// Limit is how many merged pull requests one repository's fetch will take.
//
// A list the forge truncated and this package read as complete is the silent
// pass a reconciliation exists to prevent, so a fetch that comes back at the
// limit is an error rather than an answer. The first consumer has 717 merged
// pull requests in its whole history and the window starts at adoption, so
// this is well above anything a real window holds.
const Limit = 1000

// Runner runs one gh invocation and returns its standard output.
type Runner func(args ...string) ([]byte, error)

// GH is the Runner that shells out to the gh CLI.
//
// The context is captured here rather than taken per call because
// task.PRLookup's methods take none, and that interface belongs to the
// package that decides what a lookup is.
func GH(ctx context.Context) Runner {
	return func(args ...string) ([]byte, error) {
		//nolint:gosec // the executable is this constant and the arguments are built below: a command line is what this package is for
		cmd := exec.CommandContext(ctx, "gh", args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("gh %s: %w: %s",
				strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		}
		return stdout.Bytes(), nil
	}
}

// Options is what a lookup needs to answer.
type Options struct {
	// Repos are the repositories to ask about, each owner/repo. Work lands in
	// more than one -- the first consumer's in three -- and a lookup that
	// asked about one would find no shipment of any task that landed in
	// another.
	Repos []string

	// Since is the adoption boundary: before it, work was tracked by hand, and
	// the window starts after it. That is the whole of what the boundary means
	// and the only job it has.
	//
	// It is required, because a lookup with no boundary reads every merge the
	// repository has ever had -- 717 on the first consumer's day one -- for
	// trailers that cannot name a task the board holds, since the board's ids
	// did not exist yet.
	Since time.Time

	// Known are the ids on the board: every id a definition declares and every
	// id the log has registered, but the ones the log has removed. A trailer
	// naming an id that is not one of these names a task that is not on the
	// board.
	//
	// Both halves, because the two readers disagree otherwise. task.Sync looks
	// up the tasks the LOG holds events for, so a lookup knowing only the
	// definitions would answer nothing for a task registered in the log and
	// declared in no plan -- and MergedNamingUnknown would then report its
	// pull requests as naming an id nobody holds, which the log does.
	Known []string

	// Run is how gh is run. Empty is GH with a background context, which is
	// for a caller that has no context to give; the command tree passes its
	// own.
	Run Runner
}

// Lookup is a task.PRLookup backed by gh.
//
// It fetches once, on the first question, and answers every later one from
// what that fetch returned. task.Sync asks MergedFor once per task the log
// holds -- 264 of them on the first consumer's day one -- so a lookup that
// asked the forge per task would make 264 round trips to answer one question
// each. One fetch per repository answers all of them.
type Lookup struct {
	repos []string
	since time.Time
	known map[string]struct{}
	run   Runner

	// The fetch's result, kept so that every method answers from one read of
	// the forge. The error is kept too: a failure that answered the first
	// caller and an empty forge the second would be a lookup that reports
	// nothing wrong once it has been asked twice.
	fetched  bool
	err      error
	byTask   map[string][]task.PR
	misnamed []task.Misnamed

	// edited is every pull request whose body was edited after it merged, and
	// so whose trailer is not the trailer that merged. It is a signal a caller
	// reports and not a finding: see EditedAfterMerge.
	edited []task.PR
}

// New builds a lookup, refusing one that could not answer honestly.
func New(opts Options) (*Lookup, error) {
	if len(opts.Repos) == 0 {
		return nil, errors.New("a lookup names at least one repository to ask about")
	}
	for _, repo := range opts.Repos {
		owner, name, found := strings.Cut(repo, "/")
		if !found || owner == "" || name == "" || strings.Contains(name, "/") {
			return nil, fmt.Errorf("the repository %q is not owner/repo", repo)
		}
	}
	if opts.Since.IsZero() {
		return nil, errors.New("a lookup needs the adoption boundary: with none it answers for every pull request the repository has ever merged, and none of those merged before adoption was expected to name a task")
	}
	known := make(map[string]struct{}, len(opts.Known))
	for _, id := range opts.Known {
		known[id] = struct{}{}
	}
	run := opts.Run
	if run == nil {
		run = GH(context.Background())
	}
	return &Lookup{
		repos: slices.Clone(opts.Repos),
		since: opts.Since,
		known: known,
		run:   run,
	}, nil
}

// MergedFor is every merged pull request in the window whose trailer named the
// task.
func (l *Lookup) MergedFor(id string) ([]task.PR, error) {
	if err := l.fetch(); err != nil {
		return nil, err
	}
	return slices.Clone(l.byTask[id]), nil
}

// MergedNamingUnknown is every merged pull request in the window whose trailer
// named task ids and none of them is an id the board holds.
//
// ONE shape qualifies, and the list of shapes that no longer do is the whole
// of what this package changed when the trailer requirement went:
//
//   - A body with NO trailer is not here. Nothing obliges a pull request to be
//     task work, so a body that says nothing about a task says nothing this
//     can disagree with (owner, 2026-12-14; task/reconcile.go's head).
//   - A `none` answer carrying the category of the work is not here, for the
//     same reason and more plainly: it says outright that the merge was not
//     task work.
//   - A trailer that will not PARSE is not here either. Somebody did try to
//     assert something and got it wrong, and that is worth reporting where it
//     is fixable -- the pull-request check reports it at error severity, with
//     the author looking at the body (task.CheckProposal). After the merge the
//     body cannot be corrected into a shipment at all, because a trailer read
//     later is evidence only of what a body claims now (task.Sync, unedited),
//     so a reconciliation reporting one would be reporting an unanswerable
//     finding for ever.
//   - A machine-composed body is not read at all, so it cannot be here: a
//     changelog line beginning `task:` is a release note and not a claim
//     (task.DependencyBotActor).
//   - A body EDITED after its merge is not here. Earlier it was, on the
//     grounds that the body it would be attributed from is not the body that
//     merged -- but that was a way of saying "unattributed", and the finding
//     it fed is gone. EditedAfterMerge is where those are reported now, as the
//     signal they always were.
//
// What is left is a claim that disagrees with the board: a trailer naming
// F41x where no definition declares F41x and no event has registered it.
func (l *Lookup) MergedNamingUnknown() ([]task.Misnamed, error) {
	if err := l.fetch(); err != nil {
		return nil, err
	}
	return slices.Clone(l.misnamed), nil
}

// EditedAfterMerge is every merged pull request in the window whose body was
// edited after it merged, as the forge dates both.
//
// It is the signal and not the rule. task.Sync is what skips the shipment such
// a pull request would mint, one at a time. This answers the question that
// leaves: which of them there are. It is not part of task.PRLookup because
// that interface asks what merged, and this is about what the forge said
// rather than about the board.
//
// It names nothing a caller may act on beyond reporting it, and it is reported
// as a line of output rather than as a finding. An edit after a merge is not
// proof of anything about the edit's content -- only proof that the body is no
// longer the one that merged -- and the pull request may well be attributed,
// from a trailer that was there before the edit.
func (l *Lookup) EditedAfterMerge() ([]task.PR, error) {
	if err := l.fetch(); err != nil {
		return nil, err
	}
	return slices.Clone(l.edited), nil
}

// fetch reads every repository once and indexes what came back.
func (l *Lookup) fetch() error {
	if l.fetched {
		return l.err
	}
	l.fetched = true
	l.byTask = map[string][]task.PR{}
	for _, repo := range l.repos {
		if err := l.fetchRepo(repo); err != nil {
			l.err = err
			l.byTask, l.misnamed, l.edited = nil, nil, nil
			return l.err
		}
	}
	return nil
}

// searchQuery is the one query this package makes.
//
// It is GraphQL rather than `gh pr list` for one field: lastEditedAt, which
// gh's pull-request JSON does not carry. updatedAt, which it does carry, moves
// on a comment, a label or a review, so a control built on it would refuse
// nearly every pull request in the repository.
//
// The search connection is what takes the merged:>= qualifier; the
// repository's own pullRequests connection cannot be filtered by merge date,
// and ordering it by updatedAt would not bound the window either.
//
// The author selection asks for __typename as well as the login, and that is
// not decoration. GraphQL's author is an Actor, and the login it gives
// for an App's actor is the bare slug -- `dependabot` -- where REST and a
// workflow event both say `dependabot[bot]`. Whether a body was composed by a
// machine is decided from the type (task.DependencyBotActor); asking only for
// the login matched no bot through this lookup at all, while the workflow's own
// path matched them.
const searchQuery = `query($q: String!, $cursor: String) {
  search(query: $q, type: ISSUE, first: 100, after: $cursor) {
    pageInfo { hasNextPage endCursor }
    nodes {
      ... on PullRequest {
        number
        body
        mergedAt
        lastEditedAt
        mergeCommit { oid }
        author { __typename login }
      }
    }
  }
}`

// listed is one pull request as the query returns it.
type listed struct {
	Number   int    `json:"number"`
	Body     string `json:"body"`
	MergedAt string `json:"mergedAt"`

	// LastEditedAt is when the body was last edited, as the forge wrote it,
	// and answered is whether the forge sent the field at all. The two are
	// separate because an absent field and a null one are different answers
	// -- see editOf, and task.Edit for why the difference is the whole point
	// -- and nothing in encoding/json keeps them apart on its own.
	LastEditedAt json.RawMessage `json:"lastEditedAt"`
	answered     bool

	MergeCommit struct {
		OID string `json:"oid"`
	} `json:"mergeCommit"`

	// Author is who the forge says opened it, type and login both: the same
	// App is `dependabot` here and `dependabot[bot]` in every other GitHub
	// API, so the login alone does not identify one (searchQuery,
	// dependencyBot).
	//
	// A deleted account is null here, which decodes to the zero value -- no
	// type and no login -- and is simply not Dependabot.
	Author struct {
		Type  task.AuthorType `json:"__typename"`
		Login string          `json:"login"`
	} `json:"author"`
}

// dependencyBot reports whether a machine composed this listing's body, so
// that nothing is read out of it. The judgment is task's, whole: a second copy
// of the list is drift waiting for somebody to pass the other spelling of a
// name (task.DependencyBotActor).
//
// A response carrying no __typename is not an error the way one carrying no
// lastEditedAt is. Without a type the decision falls back to the login rule,
// which refuses the bare slug, so the cost of a forge that does not answer is
// a dependency bump's changelog read for a trailer it does not have -- which
// finds none and indexes nothing -- and never a body a person wrote left
// unread.
func (l listed) dependencyBot() bool {
	return task.DependencyBotActor(l.Author.Type, l.Author.Login)
}

// UnmarshalJSON reads one pull request, and reads the presence of
// lastEditedAt out of the object's keys.
//
// It has to: encoding/json decodes a JSON null into a json.RawMessage as nil,
// which is exactly what it leaves there for a field that was not sent at all,
// so the typed decode alone cannot tell "the forge says this body has never
// been edited" from "the forge did not answer". That is the one difference
// task.Edit exists to carry, and the wrong side of it ships.
func (l *listed) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	// plain has this type's fields and none of its methods, so the decode
	// below does not call this one again.
	type plain listed
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*l = listed(p)
	l.LastEditedAt, l.answered = fields["lastEditedAt"], false
	if raw, present := fields["lastEditedAt"]; present {
		l.LastEditedAt, l.answered = raw, true
	}
	return nil
}

// answer is one page of the query's result.
type answer struct {
	Data struct {
		Search struct {
			PageInfo struct {
				HasNextPage bool   `json:"hasNextPage"`
				EndCursor   string `json:"endCursor"`
			} `json:"pageInfo"`
			Nodes []listed `json:"nodes"`
		} `json:"search"`
	} `json:"data"`
}

// fetchRepo reads one repository's merged pull requests in the window, a page
// at a time.
func (l *Lookup) fetchRepo(repo string) error {
	owner, name, _ := strings.Cut(repo, "/")
	// The qualifier is a date and the boundary is a time, so the search is
	// deliberately wider than the window and the exact comparison is made
	// below. Wider and then filtered is the safe direction: narrower would
	// drop a pull request the window holds.
	search := fmt.Sprintf("repo:%s is:pr is:merged merged:>=%s", repo, l.since.UTC().Format(time.DateOnly))

	cursor, read := "", 0
	for {
		// -f and not -F: -F interprets its value, and reads a file for one
		// that opens with @. These values are this package's own, and a
		// string is all either of them is.
		args := []string{"api", "graphql", "-f", "query=" + searchQuery, "-f", "q=" + search}
		if cursor != "" {
			args = append(args, "-f", "cursor="+cursor)
		}
		out, err := l.run(args...)
		if err != nil {
			return fmt.Errorf("asking the forge what merged in %s: %w", repo, err)
		}
		var page answer
		if err := json.Unmarshal(out, &page); err != nil {
			return fmt.Errorf("reading what the forge said about %s: %w", repo, err)
		}

		for _, listing := range page.Data.Search.Nodes {
			// The search connection is a union, and a node that is not a pull
			// request comes back as an empty object. is:pr makes that
			// impossible; a node with no number is skipped rather than read as
			// pull request zero.
			if listing.Number == 0 {
				continue
			}
			if err := l.read(owner, name, listing); err != nil {
				return err
			}
		}

		read += len(page.Data.Search.Nodes)
		if read >= Limit {
			return fmt.Errorf("the forge returned %d merged pull requests for %s, which is the limit this fetch asks for: the window since %s is too wide to read in full, and a truncated list read as complete is the silent pass a reconciliation exists to prevent",
				read, repo, l.since.UTC().Format(time.RFC3339))
		}
		if !page.Data.Search.PageInfo.HasNextPage {
			return nil
		}
		cursor = page.Data.Search.PageInfo.EndCursor
		if cursor == "" {
			return fmt.Errorf("the forge says it has more merged pull requests for %s and gives no cursor to read them with", repo)
		}
	}
}

// read decides what one listing is: in the window or not, attributable or not.
func (l *Lookup) read(owner, name string, listing listed) error {
	pr := task.PR{Owner: owner, Repo: name, Number: listing.Number, MergeCommit: listing.MergeCommit.OID}
	if strings.TrimSpace(listing.MergedAt) == "" {
		return fmt.Errorf("the forge does not say when %s merged, and the boundary is what decides whether it is in the window", pr)
	}
	mergedAt, err := time.Parse(time.RFC3339, listing.MergedAt)
	if err != nil {
		return fmt.Errorf("the forge says %s merged at %q, which is not an RFC 3339 time: %w", pr, listing.MergedAt, err)
	}
	if !mergedAt.After(l.since) {
		return nil
	}
	pr.MergedAt = mergedAt

	// Body stays empty and Edited answers in its place: see this package's
	// doc. What that answer MEANS is task.Sync's to decide, not this
	// package's.
	pr.Edited, err = editOf(pr, listing)
	if err != nil {
		return err
	}
	if pr.Edited.Answered && !pr.Edited.At.IsZero() && pr.Edited.At.After(mergedAt) {
		// The signal, and not a rule. task.Sync is what skips the shipment,
		// being the only writer of one; this says which pull requests those
		// were, because Sync skips them one at a time and says nothing about
		// the set. It is NOT added to the misnamed list: that list is claims
		// the board contradicts, and "the body moved" contradicts nothing (see
		// MergedNamingUnknown).
		if !listing.dependencyBot() {
			l.edited = append(l.edited, pr)
		}
	}
	l.index(pr, listing)
	return nil
}

// editOf reads what the forge said about edits to one body.
//
// Three answers, and the difference between two of them is the whole reason
// task.Edit is a pair. A field the forge did not return AT ALL is a question
// nobody answered; a field it returned as null is an answer, and the answer is
// that this body has never been edited. Decoding both into a string would
// spell them identically -- and the one that would then read as "never
// edited", which ships, is the one where nothing was asked.
//
// Keeping them apart takes reading the object's keys, which is what
// listed.UnmarshalJSON is for: encoding/json leaves a null and an absent
// field in the same state.
//
// A time the forge gave and this cannot read is an error rather than a
// silence. Answering from a timestamp it could not parse would report a body
// as unedited whenever the forge changed its format.
func editOf(pr task.PR, listing listed) (task.Edit, error) {
	if !listing.answered {
		// The query asks for lastEditedAt, so a response without it is a
		// forge this package cannot read -- a schema change, or an answer
		// from something that is not GitHub. It is not "never edited".
		return task.Edit{}, nil
	}
	// Only the literal null is the answer "this body has never been edited".
	// A key present with nothing under it cannot come out of valid JSON, and
	// reading it as that answer would be this file's own mistake twice over:
	// the shipping answer is the wrong side to fall to, and a case that
	// "cannot happen" is exactly where a decoder's next surprise lands.
	raw := strings.TrimSpace(string(listing.LastEditedAt))
	switch raw {
	case "":
		return task.Edit{}, nil
	case "null":
		return task.Edit{Answered: true}, nil
	}
	var at time.Time
	if err := json.Unmarshal(listing.LastEditedAt, &at); err != nil {
		return task.Edit{}, fmt.Errorf("the forge says %s was last edited at %s, which is not a time this can read: %w", pr, raw, err)
	}
	return task.Edit{Answered: true, At: at}, nil
}

// index files one pull request under every task its trailer named, and under
// the misnamed where it named only ids the board does not hold.
//
// A body edited after the merge is indexed like any other. What its trailer
// claims may be worthless, and task.Sync is what decides that from PR.Edited:
// a second refusal here would be a second rule, in the one place that does not
// see every lookup.
//
// A body naming NO task is indexed nowhere and is not a finding: that is the
// whole of the owner's ruling of 2026-12-14, and the three arms below are
// where it lands. A machine-composed body is read for nothing at all, so a
// changelog line beginning `task:` neither attributes nor misnames.
func (l *Lookup) index(pr task.PR, listing listed) {
	if listing.dependencyBot() {
		return
	}
	named, _, err := task.ParseTrailer(listing.Body)
	switch {
	case err != nil:
		// A trailer somebody wrote and got wrong. The pull-request check
		// reports it where the author can answer it; after the merge it names
		// no task and mints no shipment, so there is nothing left here to
		// disagree with (MergedNamingUnknown).
		return
	case len(named) == 0:
		// No trailer, or a `none` answer. Neither names a task.
		return
	}
	var unknown []string
	for _, id := range named {
		if _, held := l.known[id]; !held {
			unknown = append(unknown, id)
			continue
		}
		l.byTask[id] = append(l.byTask[id], pr)
	}
	// Only where the board could place NONE of them. A pull request naming one
	// real task and one typo is attributed, and the typo is the reconciliation
	// of a trailer this board already answered -- reporting it would say that
	// work nobody can place merged, when the board can place it.
	if len(unknown) == len(named) {
		l.misnamed = append(l.misnamed, task.Misnamed{PR: pr, Named: unknown})
	}
}
