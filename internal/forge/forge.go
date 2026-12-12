// Package forge answers what GitHub says about merged pull requests.
//
// It is the gh-backed half of task.PRLookup, and it is a package of its own
// because the task package shells out to nothing and requires no network to
// read state or decide a gate (reconcile.go, PRLookup). Everything that knows
// the forge exists is here.
//
// One thing it cannot do, and says so rather than pretending: PRLookup's
// contract is that both methods answer for a pull request's body AS IT STOOD
// AT MERGE, so that an edit to a merged pull request cannot mint a shipment.
// GitHub does not serve a body's earlier revisions, so this lookup reads the
// body as it stands now and therefore leaves task.PR.Body EMPTY -- which is
// the case task.Sync documents as taking the lookup at its word. The hole is
// real and narrow: somebody who can edit a merged pull request's body can
// attribute it to a task afterwards. Closing it needs a record of the body at
// merge that the forge does not keep and this tool does not yet write.
package forge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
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
	// asked about one would report every pull request of the others as
	// unattributed.
	Repos []string

	// Since is the adoption boundary: the window starts after it. It is
	// required, because a lookup with no boundary answers for every merge the
	// repository has ever had, which on the first consumer's day one is 717
	// pull requests none of which was expected to name a task.
	Since time.Time

	// Known are the ids the board declares. A pull request naming an id that
	// is not one of these is a pull request this board cannot attribute.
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
	fetched bool
	err     error
	byTask  map[string][]task.PR
	orphans []task.PR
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

// MergedWithoutTask is every merged pull request in the window this board
// cannot attribute to a task.
//
// Three shapes are unattributed: a body with no trailer at all, a body whose
// trailer names only ids no definition declares, and a body whose trailer will
// not parse -- a bare none, or one that both names a task and says none. The
// last is unattributed rather than an error, because one unreadable body must
// not cost the whole reconciliation.
//
// A none answer carrying the category of the work is NOT unattributed. It is a
// recorded answer, and 248 of the first consumer's 460 pull requests since
// phase 2 began are the plan, registry, process and dependency work it is the
// answer for: reporting those would make the check red for the ordinary state
// of the repository. Whether a category matches what the pull request touched
// is the per-pull-request check's question, and it needs a file list this
// interface does not carry.
//
// A Dependabot pull request is not unattributed either. It cannot write a
// trailer at all, and 32 of them merged in the first consumer's window.
func (l *Lookup) MergedWithoutTask() ([]task.PR, error) {
	if err := l.fetch(); err != nil {
		return nil, err
	}
	return slices.Clone(l.orphans), nil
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
			l.byTask, l.orphans = nil, nil
			return l.err
		}
	}
	return nil
}

// listed is one pull request as gh reports it.
type listed struct {
	Number      int    `json:"number"`
	Body        string `json:"body"`
	MergedAt    string `json:"mergedAt"`
	MergeCommit struct {
		OID string `json:"oid"`
	} `json:"mergeCommit"`
	Author struct {
		Login string `json:"login"`
		IsBot bool   `json:"is_bot"`
	} `json:"author"`
}

// fetchRepo reads one repository's merged pull requests in the window.
func (l *Lookup) fetchRepo(repo string) error {
	owner, name, _ := strings.Cut(repo, "/")
	// The search qualifier is a date and the boundary is a time, so the
	// search is deliberately wider than the window and the exact comparison
	// is made below. Wider and then filtered is the safe direction: narrower
	// would drop a pull request the window holds.
	out, err := l.run("pr", "list",
		"--repo", repo,
		"--state", "merged",
		"--limit", strconv.Itoa(Limit),
		"--search", "merged:>="+l.since.UTC().Format(time.DateOnly),
		"--json", "number,body,mergedAt,mergeCommit,author",
	)
	if err != nil {
		return fmt.Errorf("asking the forge what merged in %s: %w", repo, err)
	}
	var prs []listed
	if err := json.Unmarshal(out, &prs); err != nil {
		return fmt.Errorf("reading what the forge said about %s: %w", repo, err)
	}
	if len(prs) >= Limit {
		return fmt.Errorf("the forge returned %d merged pull requests for %s, which is the limit this fetch asks for, so the list may be truncated and a truncated list read as complete is the silent pass a reconciliation exists to prevent",
			len(prs), repo)
	}

	for _, listing := range prs {
		pr := task.PR{Owner: owner, Repo: name, Number: listing.Number, MergeCommit: listing.MergeCommit.OID}
		if strings.TrimSpace(listing.MergedAt) == "" {
			return fmt.Errorf("the forge does not say when %s merged, and the boundary is what decides whether it is in the window", pr)
		}
		mergedAt, parseErr := time.Parse(time.RFC3339, listing.MergedAt)
		if parseErr != nil {
			return fmt.Errorf("the forge says %s merged at %q, which is not an RFC 3339 time: %w", pr, listing.MergedAt, parseErr)
		}
		if !mergedAt.After(l.since) {
			continue
		}
		pr.MergedAt = mergedAt
		// Body stays empty: see this package's doc. The trailer below is read
		// from the body as it stands now, which is the only attribution the
		// forge can give, and handing that body on would be vouching for it
		// as the body at merge.
		l.index(pr, listing)
	}
	return nil
}

// index files one pull request under every task its trailer named, or under
// the ones this board cannot attribute.
func (l *Lookup) index(pr task.PR, listing listed) {
	named, categories, err := task.ParseTrailer(listing.Body)
	switch {
	case err != nil:
		if !isDependabot(listing.Author.Login) {
			l.orphans = append(l.orphans, pr)
		}
		return
	case len(categories) > 0:
		// A recorded answer, and not an omission.
		return
	}
	attributed := false
	for _, id := range named {
		if _, declared := l.known[id]; !declared {
			continue
		}
		attributed = true
		l.byTask[id] = append(l.byTask[id], pr)
	}
	if !attributed && !isDependabot(listing.Author.Login) {
		l.orphans = append(l.orphans, pr)
	}
}

// dependabot is the account, as the forge spells it in an author's login.
const dependabot = "dependabot"

// isDependabot reports whether a login is Dependabot's, whichever of the
// forge's two spellings it came back as: gh reports a bot as app/<name> or as
// <name>[bot] depending on its version and the field.
func isDependabot(login string) bool {
	login = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(login)), "app/")
	return login == dependabot || login == dependabot+"[bot]"
}
