package task

// Reconciliation reports where two assertions about the same work disagree:
// what a pull request's body claims, what the plans declare, what the log
// records, and what the forge says happened.
//
// It fires on an assertion and never on the ABSENCE of one, and that is the
// whole of what it is for. Earlier drafts had it report every merged pull
// request whose body named no task, at error severity -- a pull request was
// task work or it was a defect. The owner settled it against that (2026-12-14):
// "we don't want every PR to have to be part of a task", and a one-character
// typo fix "should not derail the entire pitmaster task management strategy
// because that PR wasn't part of a pre-scheduled task". Several independent
// things go on in one repository and that is ordinary. A pull request naming
// no task is simply a pull request, so nothing here reports one -- not as an
// error, not as a warning, and not as an exception a reviewed file has to
// excuse. A trailer is an enrichment somebody opted into: where one is
// present, Sync records the shipment it names, and where none is, there is
// nothing to reconcile.
//
// A task is likewise completable with no pull request at all. Reconfiguring a
// repository's settings and changing a kernel's command line are work that
// merges nothing, and the close gate has never asked for a merge (gate.go,
// CloseRefusals): nothing here may ask for one either.
//
// What that leaves is disagreement. A body names a task no board holds; the
// plans hold a heading no definition declares; a definition claims a heading
// the plans dropped; a judgment is pinned to criteria that have since moved;
// an override that should have lapsed has not. Each of those is two claims
// that cannot both be right.
//
// The two exit rules are older than any of this and stand. A reconciliation
// that loaded no definitions, or no headings, exits non-zero rather than
// reporting a clean board, because finding nothing to check is not finding
// nothing wrong. And a finding at error severity exits non-zero, because this
// repository spent nine days unable to merge anything behind a required check
// that never reported at all: it failed to start, produced no check run, and
// so could never fail.
//
// Sync is the writing half: it derives Shipped from merged pull requests and
// is the only writer of that kind. Nothing here un-ships anything.

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Severity is how much a finding matters, and the only thing an exit code is
// decided from.
//
// The line between a warning and an error is not how alarming a finding reads.
// An error is a finding where the records and the world disagree about whether
// work exists, or about whether a task exists at all -- the omission class,
// where believing the board is believing something false. A warning is one
// where the records and the world agree and a human has to decide what to do:
// an acceptance nobody has got to, an override still standing, a withdrawn
// judgment somebody built on. That line is what keeps the check red only for
// the thing nobody can see by reading the board.
type Severity int

// The severities. The order is the comparison: a caller asks whether a finding
// is at or above SeverityError and nothing else.
const (
	// SeverityUnset is the zero value, and means the producer did not say.
	// Read a finding's severity through Finding.Level, which answers for one
	// from its kind, never from this field directly: every finding written
	// before severities existed carries this.
	SeverityUnset Severity = iota

	// SeverityNote is context a reader may want and nobody has to act on.
	SeverityNote

	// SeverityWarn is a question for a human.
	SeverityWarn

	// SeverityError is the records and the world disagreeing about what
	// exists. It is what makes a reconciliation exit non-zero.
	SeverityError
)

// String renders a severity as the word a report prints, so that no reader
// ever meets a bare number.
func (s Severity) String() string {
	switch s {
	case SeverityUnset:
		return "unset"
	case SeverityNote:
		return "note"
	case SeverityWarn:
		return "warn"
	case SeverityError:
		return "error"
	default:
		return "severity(" + strconv.Itoa(int(s)) + ")"
	}
}

// Level is a finding's severity, answered from its kind where its producer set
// none. It is how every reader asks, including ExitCode.
func (f Finding) Level() Severity {
	if f.Severity != SeverityUnset {
		return f.Severity
	}
	return severityOf(f.Kind)
}

// The kinds of finding a reconciliation produces. They sit beside the load's
// own kinds (see FindingKind), which a reconciliation does not repeat: a
// caller reports both lists and ExitCode reads either.
const (
	// FindingUnaccepted reports a task whose work merged and whom nobody has
	// accepted. It is a warning and not an error on purpose: eighteen of them
	// are true on the day the migration lands, and a check that is red for
	// the ordinary state of the board is a check people learn to ignore.
	FindingUnaccepted FindingKind = "unaccepted"

	// FindingStale reports a definition claiming a heading the plans no
	// longer hold, naming both. A definition with no heading at all yields
	// nothing: a task may exist with no plan heading, because review findings
	// become tasks continually and requiring a plan pull request to register
	// one would reinstate the ceremony this design removes (design, "What is
	// left to the builder").
	FindingStale FindingKind = "stale"

	// FindingUntracked reports a task-shaped heading in the plans that no
	// definition declares. It is the one finding that answers for a
	// definition the loader skipped in silence -- a heading whose id the
	// configured pattern cannot spell is indistinguishable from prose to the
	// dialect (markdown.go, Read) -- so it is an error: a task nobody is
	// tracking is work the board cannot account for.
	FindingUntracked FindingKind = "untracked"

	// FindingDrift reports a closed task whose acceptance criteria have moved
	// since the close pinned them. It is a warning because the design
	// sanctions criteria landing in the work's own pull request, which moves
	// them by design; what it does not sanction is nobody noticing.
	FindingDrift FindingKind = "drift"

	// FindingForced reports an override that has not lapsed, carrying the
	// reason the force recorded. Lapsing is what keeps the escape hatch from
	// becoming the route (gate.go, Unlapsed), and this finding is what makes
	// a hatch that has not closed visible while it is open.
	FindingForced FindingKind = "forced"

	// FindingDependent reports one task whose own work had started against a
	// judgment that was then withdrawn and not reached again. There is one
	// per dependent, because the decision to be made is about the dependent.
	FindingDependent FindingKind = "dependent"

	// FindingVacuous reports a reconciliation that had nothing to check.
	FindingVacuous FindingKind = "vacuous"
)

// severityOf is the severity a finding of each kind carries where its producer
// set none.
//
// A kind this does not list is a warning. A finding nobody has classified must
// neither fail a check on its own nor pass as a note nobody reads, and that
// includes every kind a load produces: those are a worklist (def.go,
// FindingKind), and a flagged dependency line or the cycle this project's main
// branch already holds would otherwise make every reconciliation red.
func severityOf(kind FindingKind) Severity {
	switch kind {
	case FindingUntracked, FindingVacuous:
		return SeverityError
	// A name that resolves to no definition: a prerequisite, a range endpoint
	// or a criteria file. A dependency must name a task that is defined, and
	// anything else is an error (owner, 2026-12-14). It was a warning, on the
	// reasoning that nothing can be wrongly released behind an edge that never
	// opens -- true, and useless for diagnosis: a BC-99 typed for BC-9 was
	// accepted in silence, the task blocked for ever, and one warning among
	// fifty was the whole signal. The way past a dangling edge somebody means
	// to keep for now is a force, named and recorded, which is the hatch the
	// owner asked for (gate.go, RefusalUndeclared).
	case FindingUnknown:
		return SeverityError
	// The pull-request check's kinds (check.go). They are errors for a reason
	// of their own, stated there: each one is answerable in one line of the
	// pull request's body, by the author who is looking at it. FindingAbsent
	// is also a reconciliation's, for a merged body that named a task no board
	// holds, and it is an error there for the same reason it is an error for
	// every other kind here: the records and the world disagree about whether
	// a task exists at all.
	case FindingTrailer, FindingAbsent, FindingUnclaimed, FindingHeld:
		return SeverityError
	case FindingExempt:
		return SeverityNote
	default:
		return SeverityWarn
	}
}

// The exit statuses of the reconcile verb, which are the design's contract:
// 0 success, 1 refused. A usage error is 2 and is the CLI's to raise.
const (
	exitClean    = 0
	exitFindings = 1
)

// ExitCode is the status a reconciliation exits with: 1 where any finding is
// at or above SeverityError, 0 otherwise.
//
// It is a function rather than a line in the CLI because the rule is the
// point. A check that cannot fail is this project's recurring defect, and the
// number is pinned by a spec for that reason.
func ExitCode(findings []Finding) int {
	for _, f := range findings {
		if f.Level() >= SeverityError {
			return exitFindings
		}
	}
	return exitClean
}

// report builds a finding at the severity its kind carries, so that no
// producer in this file has to repeat the table.
func report(kind FindingKind, task, loc, msg string) Finding {
	return Finding{Kind: kind, Task: task, Loc: loc, Msg: msg, Severity: severityOf(kind)}
}

// PR identifies one pull request and carries what a reconciliation reads from
// it.
//
// A pull request is owner/repo#number and never a bare integer. Work lands in
// three repositories -- this one, jhoblitt/ceph (54 pull requests) and a
// go-ceph fork (17) -- and the numbers collide across all three, so a bare
// number would attribute one repository's merge to another's.
type PR struct {
	Owner  string
	Repo   string
	Number int

	// MergedAt is when the pull request merged, and the zero time where the
	// lookup does not say. It is what the adoption boundary is compared
	// against: a merge from before adoption was never expected to name a
	// task.
	MergedAt time.Time

	// MergeCommit is provenance a reviewer can check independently, recorded
	// in the event Sync writes and verified by nothing.
	MergeCommit string

	// Body is the body as it stood AT MERGE, and empty where the lookup does
	// not carry it. Reading the body as it stands now would let an edit to a
	// merged pull request mint a shipment retroactively, which is why this
	// field says which body it is and why Sync checks a lookup's answer
	// against it wherever it is carried.
	Body string

	// Attribution is where the claim that this pull request shipped the task
	// came from, where that is not a body at all: a lookup answering from a
	// reviewed table rather than from the forge sets it, and the shipment's
	// reason names it. Empty is the ordinary case, a body or an edit time.
	//
	// It exists so that a reader of the log can tell a shipment sourced from
	// a trailer from one sourced from a record somebody vouched for. A
	// fabricated body that passed as a forge's answer would be the one thing
	// the log must never hold -- a record whose provenance it misstates.
	Attribution string

	// Edited is what the lookup knows about edits to the body, and it is what
	// stands in for Body where a lookup cannot carry one -- which is the
	// ordinary case, because a forge's list API serves the body as it stands
	// now. A body nobody has edited since the merge still says what it said
	// at merge, whatever moment the lookup read it at; a body edited after
	// the merge says nothing about what merged. A lookup that carries
	// neither this nor Body attributes nothing (shippable).
	Edited Edit
}

// Edit is what a lookup knows about edits to a pull request's body.
//
// It is a pair and not a time because "nobody has edited it" and "nobody
// asked" must never be the same answer. A forge reports an unedited pull
// request as a null time, so a lone time field would spell the dangerous
// answer -- a lookup that never looked -- exactly as it spells the safe one,
// and the dangerous one is the default every new lookup would get for free.
type Edit struct {
	// Answered is whether the lookup looked at all. A lookup that cannot
	// answer leaves it false, and Sync then refuses to attribute a shipment
	// to a pull request whose body it carries nothing of, rather than taking
	// the index the lookup built on trust.
	Answered bool

	// At is when the body was last edited, and the zero time where the forge
	// reports no edit at all.
	At time.Time
}

// String renders a pull request as owner/repo#number, which is the only
// spelling this package writes.
func (p PR) String() string {
	return p.Owner + "/" + p.Repo + "#" + strconv.Itoa(p.Number)
}

// prExactRe matches a whole pull-request reference, and prFindRe one inside a
// sentence: an event's Reason is prose, and the reference in it is what makes
// a shipment idempotent.
var (
	prExactRe = regexp.MustCompile(`\A([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)#(\d+)\z`)
	prFindRe  = regexp.MustCompile(`\b([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)#(\d+)\b`)
)

// ParsePR reads owner/repo#number.
func ParsePR(s string) (PR, error) {
	parts := prExactRe.FindStringSubmatch(strings.TrimSpace(s))
	if parts == nil {
		return PR{}, fmt.Errorf("a pull request is owner/repo#number, and %q is not: work lands in three repositories and a bare number collides across them", s)
	}
	number, err := strconv.Atoi(parts[3])
	if err != nil {
		return PR{}, fmt.Errorf("the number of %q: %w", s, err)
	}
	return PR{Owner: parts[1], Repo: parts[2], Number: number}, nil
}

// prsNamedIn is every pull request a sentence names.
//
// It is lenient on purpose. The Reason of a Shipped event is where the pull
// request that produced it is recorded -- an Event has no field for one, and
// adding one would rewrite every id in the log (event.go, ID) -- and the
// migration's backfill writes the same kind of event from its reviewed table
// in its own words. Matching a fixed sentence would make a differently worded
// reason a second shipment of the same pull request, which an append-only log
// cannot take back.
func prsNamedIn(sentence string) []PR {
	var out []PR
	for _, parts := range prFindRe.FindAllStringSubmatch(sentence, -1) {
		number, err := strconv.Atoi(parts[3])
		if err != nil {
			continue
		}
		out = append(out, PR{Owner: parts[1], Repo: parts[2], Number: number})
	}
	return out
}

// comparePR orders pull requests, so that two runs of one reconciliation
// report them the same way round.
func comparePR(a, b PR) int {
	return cmp.Or(
		cmp.Compare(a.Owner, b.Owner),
		cmp.Compare(a.Repo, b.Repo),
		cmp.Compare(a.Number, b.Number),
	)
}

// prList names pull requests for a message, once each.
func prList(prs []PR) string {
	names := make([]string, 0, len(prs))
	for i := range prs {
		if name := prs[i].String(); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "a pull request the log does not name"
	}
	return strings.Join(names, ", ")
}

// PRLookup answers what the forge says about merged pull requests.
//
// It is an interface because the two callers cannot share an implementation: a
// spec answers from a seeded table, and CI answers from gh. Nothing in this
// package shells out to gh, and nothing in it requires a network to read
// state or decide a gate.
//
// Both methods answer for the body as it stood AT MERGE. A lookup that
// searched bodies as they stand now would let an edit to a merged pull request
// mint a shipment, so Sync checks that claim rather than taking it: against
// the body wherever a PR carries one, and against PR.Edited where it does not,
// which a lookup reading a forge's list API -- where the body is the body now
// -- has to answer. A lookup that answers with neither attributes nothing.
type PRLookup interface {
	// MergedFor is every merged pull request whose body at merge named the
	// task.
	MergedFor(task string) ([]PR, error)

	// MergedNamingUnknown is every merged pull request in the lookup's window
	// whose trailer named task ids and none of them is an id the board holds.
	//
	// A pull request naming NO task is not one of these and is not a finding of
	// any kind. Demanding a trailer of every merge was this design's own
	// mistake (see this file's head): several independent things go on in one
	// repository, and a merge that is not task work is ordinary rather than
	// unaccounted for. What is left here is a claim somebody made that nothing
	// can be matched to -- almost always a mistyped id.
	//
	// The window is the lookup's own, and the adoption boundary is where it
	// starts: before it, work was tracked by hand and the board holds none of
	// its ids.
	MergedNamingUnknown() ([]Misnamed, error)
}

// Misnamed is one merged pull request whose trailer named task ids this board
// does not hold.
//
// The ids travel with the pull request because they are the actionable part. A
// reader told only that a body "names a task this board does not hold" has to
// open the pull request to find out which; told that it names F41x, they can
// see the typo from the report.
type Misnamed struct {
	// PR is the pull request, which is the Loc of the finding.
	PR PR

	// Named are the ids its trailer named. Every one of them is an id the
	// board does not hold -- a lookup that could place any of them attributed
	// the pull request and did not report it here.
	Named []string
}

// The trailer's vocabulary. A pull request binds itself to a task with a
// trailer in its body, because a branch name only hints and this repository's
// own rule keeps task ids out of the code (design, "The task-to-pull-request
// binding is a trailer in the pull request body").
const (
	// trailerLabel opens a trailer line, colon included. It is matched
	// case-insensitively; the forge's editors and six months of habit will
	// produce both spellings.
	trailerLabel = "task:"

	// noneWord says in the body what silence now says by default: this merge
	// was not task work.
	//
	// It earns its place by being OPTIONAL and explicit. Nothing demands a
	// trailer any more, so `none` no longer buys a pull request anything --
	// what it buys a READER is the difference between an author who considered
	// the question and one who did not, on the 248 of 460 merges since phase 2
	// began that are plan, registry, process or dependency work. It is also
	// already written in bodies and in the first consumer's workflow
	// instructions, and taking it out would read those as naming a task called
	// "none".
	noneWord = "none"
)

// ParseTrailer reads a pull-request body for the tasks it names and the
// categories its none answers carry.
//
// A body naming nothing is not an error, and no caller of this makes one of
// it: a pull request is not obliged to be task work (see this file's head).
//
// A bare none IS an error, and that is not a demand for a trailer -- it is a
// demand of a trailer somebody chose to write. `none` alone says the work was
// not task work and nothing about what it was instead, so it carries a
// category (design, "Task: none must carry a category"). Which categories a
// repository uses is that repository's business and not this parser's:
// nothing here validates the word.
//
// An id is returned as written. This package does not know how a repository
// spells an id -- that is its config's answer (config.go, GrammarConfig) -- so
// a caller checks the names against the definitions it loaded.
func ParseTrailer(body string) (tasks, noneCategories []string, err error) {
	var named, categories []string
	for line := range strings.SplitSeq(body, "\n") {
		// The forge serves bodies with carriage returns, and a trailer whose
		// value ends in one would name a task nothing declares.
		value, isTrailer := cutTrailer(strings.TrimSpace(line))
		if !isTrailer {
			continue
		}
		if value == "" {
			return nil, nil, fmt.Errorf("a %s trailer names nothing; it names a task, or none with the category of the work", trailerLabel)
		}
		for _, field := range trailerFields(value) {
			field = strings.TrimSpace(field)
			if field == "" {
				continue
			}
			category, isNone := cutNone(field)
			switch {
			case !isNone:
				if !slices.Contains(named, field) {
					named = append(named, field)
				}
			case category == "":
				return nil, nil, fmt.Errorf("a %s %s trailer carries the category of the work it did instead, such as a plan or a registry change", trailerLabel, noneWord)
			default:
				categories = append(categories, category)
			}
		}
	}
	if len(named) > 0 && len(categories) > 0 {
		return nil, nil, fmt.Errorf("a trailer names a task or says %s, and this one does both: %s", noneWord, strings.Join(named, ", "))
	}
	return named, categories, nil
}

// cutTrailer reads a trailer's value off a line, whatever the case of its
// label. A word that merely begins with the label -- "Tasks: ..." -- is not
// one.
func cutTrailer(line string) (value string, ok bool) {
	if len(line) < len(trailerLabel) || !strings.EqualFold(line[:len(trailerLabel)], trailerLabel) {
		return "", false
	}
	return strings.TrimSpace(line[len(trailerLabel):]), true
}

// trailerFields splits a value on the commas between its answers, keeping a
// parenthesised category whole: `none (plan, registry)` is one answer rather
// than two unreadable ones.
func trailerFields(value string) []string {
	var fields []string
	depth, start := 0, 0
	for i, r := range value {
		switch r {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				fields = append(fields, value[start:i])
				start = i + 1
			}
		}
	}
	return append(fields, value[start:])
}

// cutNone reads a none answer and the category it carries. A bare none is a
// none answer with no category, which the caller refuses; a word that merely
// starts with the four letters is not one at all.
func cutNone(field string) (category string, ok bool) {
	if len(field) < len(noneWord) || !strings.EqualFold(field[:len(noneWord)], noneWord) {
		return "", false
	}
	rest := strings.TrimSpace(field[len(noneWord):])
	switch {
	case rest == "":
		return "", true
	case strings.HasPrefix(rest, "(") && strings.HasSuffix(rest, ")"):
		return strings.TrimSpace(rest[1 : len(rest)-1]), true
	default:
		return "", false
	}
}

// SyncActor is the Actor of every event Sync writes.
//
// A shipment is derived from the forge rather than asserted by a person, and
// this verb is who derived it. It is deliberately not a login: Actor is
// provenance and not identity (event.go, Event.Actor), and recording a human
// as the actor of a merge nobody typed anything for would be the one false
// thing in the log.
const SyncActor = "pitmaster sync"

// Sync records what has merged, and is the ONLY writer of Shipped.
//
// It is idempotent, and it is idempotent against the log rather than against a
// high-water mark: for every task the log holds, the pull requests its Shipped
// events already name are the ones not written again. That is what makes it
// safe to run on a timer and on a merge notification.
//
// Nothing un-ships. A Shipped whose pull request was later reverted stays, and
// the revert's own pull request is the next event: the log is append-only, and
// a shipment that could be withdrawn by the tool would be a record of the
// present state rather than of what happened.
//
// since is the adoption boundary, an RFC 3339 time, and empty where there is
// none. A pull request that merged at or before it is left alone, because
// nothing that merged before adoption was expected to name a task; the
// eighteen that did are the migration's reviewed table, not this verb's
// guess. A lookup that cannot date a merge while a boundary holds is an error
// rather than a shipment minted from before adoption.
//
// Only the tasks the log holds events for are looked up. A merged pull request
// naming a task nobody registered is not a registration this verb may invent
// -- the fold reports no status for such a task (fold.go, Status) -- and it is
// not lost either: it is what MergedNamingUnknown answers for.
//
// The events returned are the ones appended, which on an error is what was
// appended before it. There is no rollback: every one of them is in the log.
func Sync(l *Log, prs PRLookup, since string) ([]Event, error) {
	boundary, err := parseBoundary(since)
	if err != nil {
		return nil, err
	}
	events, err := l.Read()
	if err != nil {
		return nil, err
	}

	recorded := make(map[string]map[string]bool, len(events))
	for i := range events {
		e := &events[i]
		if e.Task == "" {
			continue
		}
		if _, held := recorded[e.Task]; !held {
			recorded[e.Task] = make(map[string]bool)
		}
		if e.Kind != Shipped {
			continue
		}
		named := prsNamedIn(e.Reason)
		for i := range named {
			recorded[e.Task][named[i].String()] = true
		}
	}

	var appended []Event
	for _, id := range slices.Sorted(maps.Keys(recorded)) {
		merged, lookupErr := prs.MergedFor(id)
		if lookupErr != nil {
			return appended, fmt.Errorf("reading the merged pull requests of %s: %w", id, lookupErr)
		}
		slices.SortFunc(merged, comparePR)
		for i := range merged {
			pr := merged[i]
			if recorded[id][pr.String()] {
				continue
			}
			ship, scopeErr := shippable(pr, id, boundary)
			if scopeErr != nil {
				return appended, scopeErr
			}
			if !ship {
				continue
			}
			tip := l.Tip()
			e := Event{Task: id, Kind: Shipped, Actor: SyncActor, Reason: shipReason(pr), Parent: tip}
			if appendErr := l.AppendAt(tip, e); appendErr != nil {
				return appended, fmt.Errorf("recording %s as shipped in %s: %w", id, pr, appendErr)
			}
			appended = append(appended, e)
			recorded[id][pr.String()] = true
		}
	}
	return appended, nil
}

// parseBoundary reads the adoption boundary. Empty is no boundary: every pull
// request the lookup reports is in scope.
func parseBoundary(since string) (time.Time, error) {
	since = strings.TrimSpace(since)
	if since == "" {
		return time.Time{}, nil
	}
	at, err := time.Parse(time.RFC3339, since)
	if err != nil {
		return time.Time{}, fmt.Errorf("the adoption boundary %q is not an RFC 3339 time: %w", since, err)
	}
	return at, nil
}

// shippable answers whether one merged pull request is a shipment of the task
// the lookup returned it for: inside the boundary, and naming the task in the
// body it carried at merge.
func shippable(pr PR, id string, boundary time.Time) (bool, error) {
	if !boundary.IsZero() {
		if pr.MergedAt.IsZero() {
			return false, fmt.Errorf("the lookup does not say when %s merged, and the adoption boundary %s is what decides whether it is in scope",
				pr, boundary.Format(time.RFC3339))
		}
		if !pr.MergedAt.After(boundary) {
			return false, nil
		}
	}
	// A lookup that carries no body has to answer for the body another way:
	// this package cannot read the forge at all, and taking the lookup's word
	// is what let an index built from the body as it stands now mint a
	// shipment (unedited).
	if pr.Body == "" {
		return unedited(pr)
	}
	named, _, err := ParseTrailer(pr.Body)
	if err != nil {
		return false, fmt.Errorf("the body %s carried at merge: %w", pr, err)
	}
	if !slices.Contains(named, id) {
		return false, fmt.Errorf("the lookup reports %s as merged for %s, and the body it carried at merge names %s: a body edited after a merge does not mint a shipment",
			pr, id, trailerNames(named))
	}
	return true, nil
}

// unedited answers for a lookup that carries no body at merge, which is the
// ordinary case: a forge's list API serves the body as it stands now, so an
// honest implementation reading one has nothing to put in PR.Body.
//
// What it must carry instead is when that body was last edited, and the reason
// is the whole of the contract. A trailer added to a pull request AFTER it
// merged would otherwise mint a shipment for work nobody attributed, and a
// shipment is not a cosmetic lie: it releases every dependent whose
// declaration names ReleaseMerged (graph.go, released), so it opens other
// tasks' claim gates. An edit made BEFORE the merge is the ordinary flow -- it
// is what the pull-request check's edited trigger exists for -- and says
// nothing against the shipment.
//
// A lookup that answers neither question is an error and not a shipment. The
// rule is the one already above it for a lookup that cannot date a merge while
// a boundary stands: where the answer decides whether a shipment may be
// written, not knowing it is reported rather than resolved in the shipment's
// favor. Nothing here un-ships: a shipment already in the log stays whatever
// a later edit does, and this decides only what is written in the first place.
//
// What each answer COSTS is the other half of the rule, and the two costs are
// not the same. A body edited after its merge is ONE pull request nobody can
// attribute: it is skipped, and every other pull request in the window ships
// as usual. Failing the run there would be worse than the lie it refuses --
// anybody able to edit one merged body could stop the recording of every
// shipment for as long as they liked, and work merging unrecorded is the
// failure this whole tool exists to end, so the control against one lie would
// become the lever against the entire record. The skip is not silent: a lookup
// that knows an edit time knows which pull requests those were, and a
// reconciliation reports them as work the records cannot account for.
//
// A lookup answering NEITHER arm stays an error, and the difference is that it
// is not one bad row. It is a lookup whose every answer would have to be taken
// on trust, so there is nothing to skip past and no subset of it to believe.
func unedited(pr PR) (bool, error) {
	switch {
	case !pr.Edited.Answered:
		return false, fmt.Errorf("the lookup carries neither the body %s had at merge nor when that body was last edited, and one of the two is what tells a trailer written before the merge from one added after it", pr)
	case pr.Edited.At.IsZero():
		// Never edited, so the body the lookup read is the body that merged.
		return true, nil
	case pr.MergedAt.IsZero():
		return false, fmt.Errorf("the lookup dates an edit to the body of %s at %s and does not say when it merged, so nothing here can tell an edit made before the merge from one made after it",
			pr, pr.Edited.At.Format(time.RFC3339))
	case pr.Edited.At.After(pr.MergedAt):
		// Skipped and not refused: one unattributable pull request is not a
		// reason to refuse the others. See above.
		return false, nil
	default:
		return true, nil
	}
}

// trailerNames says what a body named, for the message above.
func trailerNames(named []string) string {
	if len(named) == 0 {
		return "no task"
	}
	return strings.Join(named, ", ")
}

// shipReason is the Reason of a Shipped event: the pull request it was derived
// from and the commit it merged as, which is what a reviewer checks and what a
// later sync reads to know the shipment is already recorded.
func shipReason(pr PR) string {
	reason := pr.String() + " merged"
	if pr.MergeCommit != "" {
		reason += " at " + pr.MergeCommit
	}
	if pr.Attribution != "" {
		reason += ", attributed by " + pr.Attribution
	}
	return reason
}

// Heading is one task-shaped heading in the tracked repository's plans, found
// by a scan that does not go through the dialect.
type Heading struct {
	// ID is the id the heading names.
	ID string

	// Text is the heading as written, which is what a definition's Heading
	// field claims and so what a stale claim is compared against.
	Text string

	// Loc is the path and line somebody has to open.
	Loc string
}

// PlanHeadings is every task-shaped heading the plans hold at ref.
//
// It exists because the definitions cannot answer for themselves. A heading
// whose id the configured pattern cannot spell is indistinguishable from prose
// to the dialect and is skipped in silence (markdown.go, Read), so counting
// the definitions could never reveal a task nobody is tracking. This scan
// therefore differs from the dialect in exactly one rule -- what an id looks
// like -- and reconciliation compares the two sets.
//
// The shape it accepts is a heading whose text begins with at most one word
// of label before the id, as the dialect's own reading does, where the id
// starts with a capital and carries a digit or a hyphen. Measured against the
// first consumer's phase-2 plan set: 194 candidates, every one of them a task
// heading, and no task heading missed, including T-gate, whose id has no
// digit at all. The cost is a prose heading written in that shape, which is
// reported as untracked until somebody rewords it or widens the pattern; the
// alternative is a task the board never mentions, which is the failure this
// tool exists for.
func PlanHeadings(repo, ref string, cfg Config) ([]Heading, error) {
	exact, _, err := idPattern(cfg.Grammar.ID)
	if err != nil {
		return nil, err
	}
	paths, err := treePaths(repo, ref)
	if err != nil {
		return nil, fmt.Errorf("listing %s: %w", ref, err)
	}
	slices.Sort(paths)

	var out []Heading
	for _, p := range paths {
		if !matchesAny(cfg.PlanGlobs, p) {
			continue
		}
		data, readErr := catBlob(repo, ref, p)
		if readErr != nil {
			return nil, fmt.Errorf("reading headings: %w", readErr)
		}
		out = append(out, headingsIn(p, data, exact)...)
	}
	return out, nil
}

// headingsIn reads one file's task-shaped headings. Fenced content is skipped
// for the dialect's reason: a plan's samples hold headings nobody wrote as
// definitions.
func headingsIn(path string, data []byte, exact *regexp.Regexp) []Heading {
	var out []Heading
	fence := ""
	for i, line := range strings.Split(string(data), "\n") {
		if marker := fenceMarker(line); marker != "" {
			if fence == "" {
				fence = marker
			} else if strings.HasPrefix(marker, fence) {
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		head := headingRe.FindStringSubmatch(line)
		if head == nil {
			continue
		}
		text := strings.TrimSpace(head[2])
		id, ok := headingID(text, exact)
		if !ok {
			continue
		}
		out = append(out, Heading{ID: id, Text: text, Loc: at(path, i+1)})
	}
	return out
}

// headingID reads the id a heading names. The structure is the dialect's --
// at most one word of label before the id, which is what keeps a section
// heading from reading as a definition -- and only the id test differs: the
// configured pattern OR the shape below, so that the scan is a superset of
// what the dialect reads.
func headingID(text string, exact *regexp.Regexp) (string, bool) {
	before, _, found := strings.Cut(text, ":")
	if !found {
		return "", false
	}
	words := strings.Fields(before)
	if len(words) == 0 || len(words) > 2 {
		return "", false
	}
	word := words[len(words)-1]
	if exact.MatchString(word) || idShaped(word) {
		return word, true
	}
	return "", false
}

// idShapeMax is the longest an id-shaped word may be. A longer one is a
// sentence, not an id.
const idShapeMax = 16

// idShaped reports whether a word looks like a task id to a reader: it starts
// with a capital, it carries a digit or a hyphen, and it holds nothing else a
// word would not. The capital is what keeps "## Round 8: ..." and "## v1.2:
// ..." out; the digit-or-hyphen is what keeps "## Scope: ..." out while
// letting T-gate in.
func idShaped(word string) bool {
	if len(word) < 2 || len(word) > idShapeMax {
		return false
	}
	if word[0] < 'A' || word[0] > 'Z' {
		return false
	}
	marked := false
	for i := range len(word) {
		c := word[i]
		switch {
		case isDigit(c), c == '-':
			marked = true
		case isLetter(c), c == '.':
		default:
			return false
		}
	}
	return marked
}

// Records is everything a reconciliation reads, other than the forge.
type Records struct {
	// Defs are the definitions a load read, and Headings the scan of the same
	// ref's plans. Either being empty is FindingVacuous.
	Defs     map[string]Def
	Headings []Heading

	// Events are the log, in the log's order. The states are folded here
	// rather than taken as an argument, so that a reconciliation cannot be
	// handed states that disagree with the events it reads.
	Events []Event

	// Graph is the graph built from Defs AND the load's findings. It must be
	// that graph: an override is reported as standing because a gate would
	// raise its refusal again, and a graph built without the findings reports
	// a task whose dependency line nobody could read as complete (graph.go,
	// BuildGraph).
	Graph Graph
}

// Reconcile is every disagreement the records and the forge hold between them.
//
// The load's own findings are not repeated here. A caller reports them beside
// these, and ExitCode reads either list.
//
// A lookup that cannot answer is an error and no findings at all. A partial
// list read as complete is the silent pass this check exists to prevent.
func Reconcile(r Records, prs PRLookup) ([]Finding, error) {
	// Nothing to check is the first answer, and the only one. A
	// reconciliation over an empty definition set would otherwise report one
	// untracked heading per task in the plans and bury the one thing it has
	// to say.
	if len(r.Defs) == 0 || len(r.Headings) == 0 {
		return []Finding{vacuity(r)}, nil
	}

	misnamed, err := prs.MergedNamingUnknown()
	if err != nil {
		return nil, fmt.Errorf("reading the merged pull requests that name a task this board does not hold: %w", err)
	}
	findings := reconcileMisnamed(misnamed)

	states := Fold(r.Events)
	history := historyOf(r.Events)
	for _, id := range slices.Sorted(maps.Keys(states)) {
		findings = append(findings, reconcileTask(r, states, history[id], id)...)
	}
	return append(findings, reconcileHeadings(r)...), nil
}

// vacuity is the one finding a reconciliation with nothing to check reports.
func vacuity(r Records) Finding {
	var msg string
	switch {
	case len(r.Defs) == 0 && len(r.Headings) == 0:
		msg = "this reconciliation read no definition and found no heading, so it checked nothing at all"
	case len(r.Defs) == 0:
		msg = "this reconciliation read no definitions at all, so every check below it passed over an empty board"
	default:
		msg = "this reconciliation found no headings at all, so it cannot tell a task nobody tracks from a plan with no tasks in it"
	}
	return report(FindingVacuous, "", "", msg+"; finding nothing to check is not finding nothing wrong")
}

// reconcileMisnamed reports the merged pull requests whose trailers named a
// task no board holds.
//
// It is the one thing left of the check that used to report every merge naming
// no task (see this file's head). The difference is the whole point: a body
// that names nothing asserts nothing, and a body that names F41x asserts that
// a task called F41x exists. The second disagrees with the board, which is what
// a reconciliation is for; the first disagrees with nobody.
//
// A mistyped id is the ordinary cause, and it costs twice -- the trailer
// records nothing, and the shipment the author meant to record was never
// written.
func reconcileMisnamed(misnamed []Misnamed) []Finding {
	slices.SortFunc(misnamed, func(a, b Misnamed) int { return comparePR(a.PR, b.PR) })
	findings := make([]Finding, 0, len(misnamed))
	for i := range misnamed {
		m := &misnamed[i]
		findings = append(findings, report(FindingAbsent, "", m.PR.String(), fmt.Sprintf(
			"%s names %s, and no task of that name is on this board: no definition pitmaster read declares it and the log has never registered it, so the trailer records nothing and the shipment it meant was never written",
			m.PR, trailerNames(m.Named))))
	}
	return findings
}

// reconcileTask is everything the records and the forge say about one task.
//
// A task accepted with NO merged pull request is deliberately not among them,
// and the omission is the owner's ruling (2026-12-14): a task must be
// completable with no pull request at all. Reconfiguring a repository's
// settings and changing a kernel's command line are his examples, and they
// merge nothing. Earlier drafts reported such a task at error severity, and
// then needed a second finding at note severity to exempt the 195 tasks the
// migration closed by hand from it -- 195 lines of report whose whole content
// was that a check was not checking something. Both are gone: the close gate
// has never asked for a merge (gate.go, CloseRefusals) and nothing here asks
// for one either.
//
// What that drops with them is the sharper check the owner did name -- a task
// the log records SHIPPED whose pull request the forge says never merged.
// Nothing here can ask it: a lookup answers which pull requests it found
// merged in its window, so a pull request missing from that answer may have
// failed to merge, may have merged before the boundary, or may have merged
// with a body naming nothing -- which is every shipment the migration wrote
// from its reviewed table. A check that cannot tell those apart would
// manufacture exactly the errors this change removes. Asking it takes a
// per-pull-request query the lookup does not make.
func reconcileTask(r Records, states map[string]State, h judgment, id string) []Finding {
	var findings []Finding
	st := states[id]

	if st.Status == StatusShipped {
		findings = append(findings, report(FindingUnaccepted, id, "", fmt.Sprintf(
			"%s merged in %s and nobody has accepted it", id, prList(h.shipped))))
	}

	// A judgment that pinned nothing has nothing to compare: an adoption
	// close carries no criteria, because none existed when the work merged.
	if def, declared := r.Defs[id]; declared && st.Status == StatusDone && st.DefHash != "" {
		if CriteriaPin(id, def.Criteria) != st.DefHash {
			findings = append(findings, report(FindingDrift, id, "", fmt.Sprintf(
				"the acceptance criteria of %s are not the ones its acceptance pinned, so what was accepted and what the definition now asks for are two different lists", id)))
		}
	}

	for _, name := range Unlapsed(r.Graph, r.Defs, states, id) {
		findings = append(findings, report(FindingForced, id, "", fmt.Sprintf(
			"the override of %s on %s still stands: %s", name, id, forcedReason(h.forced[name]))))
	}

	if h.withdrawn {
		for _, d := range ClaimedDependents(r.Graph, states, id) {
			findings = append(findings, report(FindingDependent, d.Task, "", fmt.Sprintf(
				"%s is %s and waits on %s, whose judgment was withdrawn and not reached again", d.Task, statusName(d.Status), id)))
		}
	}
	return findings
}

// forcedReason is the reason a force recorded, for a message. A force this
// package writes carries one; one written by hand may not.
func forcedReason(reason string) string {
	if strings.TrimSpace(reason) == "" {
		return "no reason was recorded"
	}
	return reason
}

// reconcileHeadings compares the definitions with the plans' headings, in both
// directions.
func reconcileHeadings(r Records) []Finding {
	held := make(map[string]bool, len(r.Headings))
	for _, h := range r.Headings {
		held[h.Text] = true
	}
	claimed := make(map[string]bool, len(r.Defs))
	for _, def := range r.Defs {
		if def.Heading != "" {
			claimed[def.Heading] = true
		}
	}

	var findings []Finding
	for _, id := range slices.Sorted(maps.Keys(r.Defs)) {
		// A definition with no heading is not a finding: a task may exist
		// with no plan heading at all.
		if heading := r.Defs[id].Heading; heading != "" && !held[heading] {
			findings = append(findings, report(FindingStale, id, "", fmt.Sprintf(
				"the definition of %s claims the heading %q, which the plans no longer hold", id, heading)))
		}
	}
	for _, h := range r.Headings {
		// A heading whose id a definition declares is that definition's
		// heading, reworded: the stale claim above is the one finding for it,
		// and reporting this end of it as well would double every rewrite.
		if _, declared := r.Defs[h.ID]; declared || claimed[h.Text] {
			continue
		}
		findings = append(findings, report(FindingUntracked, h.ID, h.Loc, fmt.Sprintf(
			"the plans hold the heading %q and no definition declares %s, so pitmaster is tracking no such task", h.Text, h.ID)))
	}
	return findings
}

// judgment is what the log's ORDER says about one task, which the fold does
// not keep: which kind of close it last had, whether a withdrawal came after
// it, the pull requests its shipments name, and the reason of the latest force
// over each refusal.
type judgment struct {
	closed    EventKind
	withdrawn bool
	shipped   []PR
	forced    map[string]string
}

// historyOf reads the log once for every task's judgment.
func historyOf(events []Event) map[string]judgment {
	out := make(map[string]judgment, len(events))
	for i := range events {
		e := &events[i]
		if e.Task == "" {
			continue
		}
		h, held := out[e.Task]
		if !held {
			h.forced = make(map[string]string)
		}
		switch e.Kind {
		case Done, ClosedAtAdoption:
			h.closed = e.Kind
			h.withdrawn = false
		case Retracted:
			// A retraction withdraws the task's last advancing judgment,
			// which on a task with no close is the claim. A withdrawn claim
			// released no dependent, so it is not what this reports.
			if h.closed != "" {
				h.withdrawn = true
			}
		case Shipped:
			h.shipped = append(h.shipped, prsNamedIn(e.Reason)...)
		case Forced:
			if e.Overrides != "" {
				h.forced[e.Overrides] = e.Reason
			}
		case Registered, Claimed, Released, Adoption:
			// These say nothing about a judgment.
		}
		out[e.Task] = h
	}
	return out
}
