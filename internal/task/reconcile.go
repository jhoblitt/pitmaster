package task

// Reconciliation is the half of this tool that reads the records against the
// world, and the reason it exists is the half of that which reads the world
// against the records.
//
// Every other check in this package fires on something somebody wrote: a
// definition contradicting a plan, a judgment pinned to criteria that have
// since moved, an override that should have lapsed. MergedWithoutTask fires
// on NOTHING being written, which is the failure that produced this tool --
// nine days of hand-kept records drifting to 32% compliance because work
// merged and nobody recorded that it had. A check that only validates what
// exists cannot see that, and the first draft of this design, whose every
// finding fired on a record, produced zero findings for it.
//
// The two exit rules come from the same history. A reconciliation that loaded
// no definitions, or no headings, exits non-zero rather than reporting a clean
// board, because finding nothing to check is not finding nothing wrong. And a
// finding at error severity exits non-zero, because this repository spent nine
// days unable to merge anything behind a required check that never reported at
// all: it failed to start, produced no check run, and so could never fail.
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
	// FindingUnattributed reports a merged pull request this board cannot
	// attribute to a task. It is the finding the first draft of this design
	// lacked and the whole reason the tool exists: every other check fires on
	// a record, and this one fires on the absence of one.
	FindingUnattributed FindingKind = "unattributed"

	// FindingNontask reports a merged pull request the repository's reviewed
	// record accounts for as not task work (reviewed.go, NonTaskRow). It is
	// what a `Task: none (<category>)` trailer would have said, written for the
	// merges where nobody could write one -- the first consumer's twelve,
	// merged during the conversion before the pull-request check existed.
	//
	// It is reported only where the forge says the pull request merged as the
	// row's own merge commit (FindingUnchecked), so a note here says that a
	// reviewed row and the repository agree about which merge this is.
	//
	// It is a note and not silence, which is the ruling FindingAdopted and
	// FindingExempt have already made twice over: what a check is NOT checking
	// has to be visible, and an exemption nothing reports is how a record of
	// exemptions becomes the place to park what nobody re-reads. The row's own
	// reason is in the message, so a reader is told what was recorded rather
	// than merely that something was.
	FindingNontask FindingKind = "nontask"

	// FindingContradicted reports a row of that record naming a pull request
	// this board DOES attribute to a task. The row says the merge was not task
	// work and the board says which task it was; they cannot both be right,
	// and whichever is wrong is wrong about merged work. So it is an error and
	// not a no-op: the row is refused rather than passed over, and the merge
	// keeps whatever attribution the board has.
	FindingContradicted FindingKind = "contradicted"

	// FindingUnmatched reports a row of that record naming a merge the
	// lookup's window does not hold: a pull request that does not exist, one
	// never merged, or one that merged at or before adoption and so was never
	// expected to name a task. A mistyped number is the ordinary cause, and it
	// costs twice -- the row accounts for nothing, and the merge it meant is
	// still being reported as unattributed.
	FindingUnmatched FindingKind = "unmatched"

	// FindingUnchecked reports a row of that record naming the right pull
	// request and the wrong merge: its merge commit is not the one the forge
	// says the pull request merged as, or the lookup cannot say what it merged
	// as at all.
	//
	// The commit is the one part of a row a reviewer can check without taking
	// anybody's word, so a row matched on its pull request's NAME alone would
	// make that field decorative -- it would excuse whatever that number turned
	// out to have merged, including a re-merge or a head nobody read. The
	// unattributed error stands beside this one: a row that does not match is
	// not a row that excuses anything.
	FindingUnchecked FindingKind = "unchecked"

	// FindingUnaccepted reports a task whose work merged and whom nobody has
	// accepted. It is a warning and not an error on purpose: eighteen of them
	// are true on the day the migration lands, and a check that is red for
	// the ordinary state of the board is a check people learn to ignore.
	FindingUnaccepted FindingKind = "unaccepted"

	// FindingUnmerged reports a task accepted against criteria whose lookup
	// reports no merged pull request at all. The records say the work landed
	// and the forge does not.
	FindingUnmerged FindingKind = "unmerged"

	// FindingAdopted reports a task accepted by the migration rather than by
	// a close, and so exempt from FindingUnmerged. It predates the trailer:
	// no pull request body of this repository has ever carried one, so asking
	// the forge about such a task could only ever report every one of them as
	// unmerged and make the check red on the day it lands. It is reported
	// rather than passed over in silence, so that what the check is NOT
	// checking is visible.
	FindingAdopted FindingKind = "adopted"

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
	case FindingUnattributed, FindingUnmerged, FindingUntracked, FindingVacuous:
		return SeverityError
	// The reviewed non-task record's own refusals (reviewed.go). They are
	// errors for the reason its rows are refused rather than reported: a row
	// retires the one finding that fires on nothing being written, so a row
	// nobody can match is a record the board cannot stand behind.
	case FindingContradicted, FindingUnmatched, FindingUnchecked:
		return SeverityError
	// The pull-request check's kinds (check.go). They are errors for a reason
	// of their own, stated there: each one is answerable in one line of the
	// pull request's body, by the author who is looking at it.
	case FindingUnnamed, FindingTrailer, FindingAbsent, FindingUnclaimed, FindingHeld:
		return SeverityError
	case FindingAdopted, FindingExempt, FindingNontask:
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

	// MergedWithoutTask is every merged pull request in the lookup's window
	// that this board cannot attribute to a task: one naming no task at all,
	// and one naming an id nothing on the board declares. The window is the
	// lookup's own, and the adoption boundary is where it starts -- nothing
	// that merged before adoption was expected to name a task.
	MergedWithoutTask() ([]PR, error)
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

	// noneWord is the honest answer for the plan, registry, process and
	// dependency work that is not task work -- measured, 248 of the 460 pull
	// requests merged since phase 2 began -- and so a scheme with no answer
	// for it would be bypassed on its first day.
	noneWord = "none"
)

// ParseTrailer reads a pull-request body for the tasks it names and the
// categories its none answers carry.
//
// A body naming nothing is not an error. What a body says is this function's
// answer; whether naming nothing is allowed is the merge gate's judgment, and
// a reconciliation's.
//
// A bare none IS an error. As a single word it is also the one-call fix for
// any red check, which makes it the predicted bypass, so it carries a category
// that a reconciliation can compare with what the pull request touched
// (design, "Task: none must carry a category"). Which categories a repository
// uses is that repository's business and not this parser's: nothing here
// validates the word.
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
// not lost either: it is what MergedWithoutTask answers for.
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

	// NonTask is the repository's reviewed record of the merges that were not
	// task work, read at the same ref as everything else here (reviewed.go,
	// LoadNonTask). Empty is a repository that records none, and every merged
	// pull request this board cannot attribute is then an error as before.
	NonTask []NonTaskRow
}

// Reconcile is every contradiction and every omission the records and the
// forge hold between them.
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

	unattributed, err := prs.MergedWithoutTask()
	if err != nil {
		return nil, fmt.Errorf("reading the merged pull requests that name no task: %w", err)
	}
	findings, err := reconcileUnattributed(r, prs, unattributed)
	if err != nil {
		return nil, err
	}

	states := Fold(r.Events)
	history := historyOf(r.Events)
	for _, id := range slices.Sorted(maps.Keys(states)) {
		taskFindings, taskErr := reconcileTask(r, states, history[id], prs, id)
		if taskErr != nil {
			return nil, taskErr
		}
		findings = append(findings, taskFindings...)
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

// nonTask is one row of the reviewed record with its pull request parsed, so
// that the two readings below compare one spelling of a name.
type nonTask struct {
	pr  PR
	row NonTaskRow
}

// reconcileUnattributed judges the merged pull requests this board cannot
// attribute against the repository's reviewed non-task record.
//
// A merge the record accounts for is a NOTE rather than the error it would
// otherwise be, carrying the row's own reason so that a reader is told what
// was recorded and not merely that something was.
//
// A row answers for a pull request on TWO counts, and the second is what makes
// the record a reviewed channel rather than a flag with extra steps. The name
// says which pull request the row is about; the merge commit says which merge,
// and it is the one part of a row a reviewer can check without taking anybody's
// word -- `git show` it, and the diff either does task work or it does not.
// Matching on the name alone would make that field decorative: a row would then
// excuse owner/repo#731 whatever #731 turned out to have merged, and a pull
// request re-merged, or merged from a head other than the one the reviewer
// read, would still be excused by a row attesting to something nobody looked
// at. So the commits are compared, and a row whose commit is not the pull
// request's excuses nothing (FindingUnchecked).
//
// What a row is otherwise checked against is the unattributed list itself, and
// nothing else. That is what keeps the record from silencing anything: a row
// can only ever retire a finding that was there to retire, so a file full of
// rows for merges nobody questioned retires nothing and says so. The two ways
// a row matches no such merge are different mistakes and are reported as two
// findings -- see FindingContradicted and FindingUnmatched -- and the lookup is
// asked which only when a row has failed to match, so the ordinary
// reconciliation, whose record accounts for every unattributed merge or holds
// no row at all, asks the forge nothing it did not ask before.
func reconcileUnattributed(r Records, prs PRLookup, unattributed []PR) ([]Finding, error) {
	rows := make([]nonTask, 0, len(r.NonTask))
	held := make(map[string]int, len(r.NonTask))
	for _, row := range r.NonTask {
		// A row whose pull request does not read is ParseNonTaskTable's
		// refusal, and this is not that path twice: Records is a caller's to
		// build, and a row assembled by hand is checked here or nowhere.
		pr, err := ParsePR(row.PR)
		if err != nil {
			return nil, fmt.Errorf("the non-task record's row at %s: %w", row.Loc, err)
		}
		held[pr.String()] = len(rows)
		rows = append(rows, nonTask{pr: pr, row: row})
	}

	slices.SortFunc(unattributed, comparePR)
	findings := make([]Finding, 0, len(unattributed)+len(rows))
	matched := make([]bool, len(rows))
	for i := range unattributed {
		pr := &unattributed[i]
		at, recorded := held[pr.String()]
		if !recorded {
			findings = append(findings, report(FindingUnattributed, "", pr.String(), fmt.Sprintf(
				"%s merged naming no task this board holds, so whatever it shipped is work the records do not account for", pr)))
			continue
		}
		// The row named this pull request, so it is not a row that matched
		// nothing whatever the commits say: its own defect is reported here,
		// once, rather than again below as a row nobody could place.
		matched[at] = true
		if unvouched, ok := vouches(*pr, rows[at].row); !ok {
			// Two findings, and the unattributed one STAYS. A row that does not
			// match is not a row that excuses anything, and dropping the
			// omission here would let a wrong commit do exactly what a right
			// one does.
			findings = append(findings, unvouched, report(FindingUnattributed, "", pr.String(), fmt.Sprintf(
				"%s merged naming no task this board holds, so whatever it shipped is work the records do not account for", pr)))
			continue
		}
		findings = append(findings, report(FindingNontask, "", pr.String(), fmt.Sprintf(
			"%s merged as %s is recorded as not task work, %s: %s (%s)", pr, rows[at].row.Commit,
			strings.TrimSpace(rows[at].row.Category), strings.TrimSpace(rows[at].row.Reason), rows[at].row.Loc)))
	}
	if slices.Contains(matched, false) {
		unmatched, err := refusedRows(r, prs, rows, matched)
		if err != nil {
			return nil, err
		}
		findings = append(findings, unmatched...)
	}
	return findings, nil
}

// vouches answers whether one row's merge commit is the merge the pull request
// actually had, which is the whole of what a reviewer checked when they read
// the row.
//
// Two arms, and they are the pair this package already keeps for an edited body
// (Edit): "the commits differ" and "the lookup did not say what merged" are
// different answers and neither of them excuses anything. A lookup that cannot
// say what a pull request merged as cannot be used to confirm that the right
// thing merged, so the silent arm refuses too -- collapsing it onto the
// excusing side would make every row pass for any lookup that answered less
// than it should.
//
// The comparison ignores case. A row's own pattern admits only lowercase hex
// (reviewed.go, NonTaskRow), but how a lookup spells an object name is not this
// package's to assume, and the spelling is not what either side is asserting.
func vouches(pr PR, row NonTaskRow) (Finding, bool) {
	switch {
	case pr.MergeCommit == "":
		return report(FindingUnchecked, "", row.Loc, fmt.Sprintf(
			"this row records %s as not task work on the word of the merge commit %s, and the lookup does not say what %s merged as: nothing here confirms that the merge the row was reviewed against is the one that landed, so the row excuses nothing",
			pr, row.Commit, pr)), false
	case !strings.EqualFold(pr.MergeCommit, row.Commit):
		return report(FindingUnchecked, "", row.Loc, fmt.Sprintf(
			"this row records %s as not task work as merged at %s and the forge says it merged as %s, so the merge somebody reviewed is not the merge this accounts for and the row excuses nothing",
			pr, row.Commit, pr.MergeCommit)), false
	}
	return Finding{}, true
}

// refusedRows reports the rows that matched no unattributed merge, in the
// record's own order, so that somebody fixing the file meets its rows the way
// they are written.
//
// Which of the two refusals a row gets turns on whether this board attributes
// its pull request to a task, which is what the attributions below answer. A
// row for a merge the board attributes is a CONTRADICTION: it says no task and
// the board names one. A row that matches neither is an UNMATCHED row, and the
// message names the three honest causes rather than picking one, because this
// cannot tell them apart and each sends the reader somewhere different: a
// mistyped number, a merge from before adoption, or a pull request this board
// already accounts for without a row -- a body that said `Task: none`, or an
// author who cannot write a trailer at all.
func refusedRows(r Records, prs PRLookup, rows []nonTask, matched []bool) ([]Finding, error) {
	attributed, err := attributions(r, prs)
	if err != nil {
		return nil, err
	}
	var findings []Finding
	for i := range rows {
		if matched[i] {
			continue
		}
		pr, loc := rows[i].pr, rows[i].row.Loc
		named, isAttributed := attributed[pr.String()]
		if isAttributed {
			findings = append(findings, report(FindingContradicted, "", loc, fmt.Sprintf(
				"this row records %s as not task work and this board attributes it to %s, so one of the two is wrong about what merged; the row is refused and the attribution stands",
				pr, strings.Join(named, ", "))))
			continue
		}
		findings = append(findings, report(FindingUnmatched, "", loc, fmt.Sprintf(
			"this row records %s as not task work and this reconciliation reports no unattributed merge of it, so it accounts for nothing: the number may be wrong, the merge may be from before adoption, or this board may already account for it without a row",
			pr)))
	}
	return findings, nil
}

// attributions is the tasks this board attributes each merged pull request to,
// by the pull request's name.
//
// It asks the lookup once per declared task, which is how the lookup is seeded
// in the first place (session.go, lookup) and therefore the whole of what it
// can attribute. It is built only when a row of the non-task record matched
// nothing: a reconciliation whose record is right asks nothing extra, and a
// fetch-backed lookup answers all of these from the one fetch it already made
// (forge.go, Lookup).
func attributions(r Records, prs PRLookup) (map[string][]string, error) {
	out := make(map[string][]string)
	for _, id := range slices.Sorted(maps.Keys(r.Defs)) {
		merged, err := prs.MergedFor(id)
		if err != nil {
			return nil, fmt.Errorf("reading the merged pull requests of %s: %w", id, err)
		}
		for i := range merged {
			name := merged[i].String()
			out[name] = append(out[name], id)
		}
	}
	return out, nil
}

// reconcileTask is everything the records and the forge say about one task.
func reconcileTask(r Records, states map[string]State, h judgment, prs PRLookup, id string) ([]Finding, error) {
	var findings []Finding
	st := states[id]

	switch {
	case st.Status == StatusShipped:
		findings = append(findings, report(FindingUnaccepted, id, "", fmt.Sprintf(
			"%s merged in %s and nobody has accepted it", id, prList(h.shipped))))
	case st.Status == StatusDone && h.closed == ClosedAtAdoption:
		findings = append(findings, report(FindingAdopted, id, "", id+
			" was closed by hand before the log existed, so no pull request of it was ever expected to name it and the merged-pull-request check exempts it"))
	case st.Status == StatusDone:
		merged, err := prs.MergedFor(id)
		if err != nil {
			return nil, fmt.Errorf("reading the merged pull requests of %s: %w", id, err)
		}
		if len(merged) == 0 {
			findings = append(findings, report(FindingUnmerged, id, "", id+
				" is accepted and no merged pull request names it, so the records say work landed that the forge does not"))
		}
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
	return findings, nil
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
