package task

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// A gate is a question asked at a moment, not a thing that is configured. The
// start gate asks whether every dependency is done, whether a task this one
// conflicts with is in progress, and whether anybody has written down what
// finishing the task means; the acceptance gate asks whether
// anybody is working on the task and whether every criterion has an answer, and
// `record` asks that first question too, since a result is recorded against
// work somebody is doing. Neither gate is a security boundary and the design
// says so outright: the closer supplies its own evidence and types its own
// actor, the tool never runs the command it records, and nothing here depends
// on two actors differing, because in a one-human project they never do. What
// a gate refuses is an honest mistake -- starting a task whose prerequisites
// are not done, or whose obligations nobody wrote down, answering a criterion
// of a task nobody has started, and accepting one whose criteria nothing has
// answered.
//
// Every refusal has a name, and that name is the whole mechanism behind the
// escape hatch: --force waives every refusal standing in front of the act it is
// given to and records each by name. The name is the FACT and not the gate that
// saw it, so nobody types one exception per gate for one judgment -- but
// whether a recorded override reaches a LATER act is a separate question, and
// it turns on what the fact is about rather than on the name (carries).
//
// Whether a refusal may be waived AT ALL is a third question about the same
// kind, and three refusals answer no: a task the board does not hold, one
// already accepted, and one taken off the board. None of them leaves an act for
// an exception to let through (forceable).

// ErrRefused reports a gate that would not act. It is the exit-code contract's
// refusal, as against a usage error, so a caller can tell the two apart
// without reading the message.
var ErrRefused = errors.New("the gate refused")

// op is the act a refusal was raised against. It is what a message names when
// it says who said no, and it is not part of a refusal's identity.
//
// It was, and that was the defect this replaced: a refusal's name used to begin
// with the act, so one fact had two names -- `start:blocked:D-1` and
// `close:blocked:D-1` -- and waiving one left the other standing, which made
// the two gates' agreement about what a dependency is into two separate
// exceptions somebody had to type. An override waives the fact, so the fact has
// one name (Refusal.Name) and the act is only ever wording.
//
// It is unexported because nothing outside this package asks about one. A force
// used to name the act, which is how the caller came to need it; now the verb
// that was given --force knows which act it is.
type op string

const (
	// opStart names what the start gate refuses.
	opStart op = "start"

	// opRecord names what record refuses.
	opRecord op = "record"

	// opClose names what the acceptance gate refuses.
	opClose op = "close"

	// opDepend names what declaring a dependency refuses.
	opDepend op = "depend"

	// opConflict names what declaring a conflict refuses.
	opConflict op = "conflict"
)

// RefusalKind is what a gate refused on.
//
// Each value is written into a Forced event's Overrides field and compared for
// equality when an override is tested for lapsing, so it is frozen: renaming
// one would orphan every force in the log that quoted it.
type RefusalKind string

const (
	// RefusalUnadded reports an act on a task the board does not hold. Every
	// act presupposes a definition: the fold reports no status for such a task
	// and invents none, so an event that landed on one would be state that
	// exists and is never reported -- the silent loss this design refuses
	// everywhere else.
	//
	// No --force waives it (forceable). Nothing coherent is being excepted: a task the board does not hold is not
	// a judgment anybody can take an exception to, and waiving it wrote the
	// board a row for a task nobody ever added.
	RefusalUnadded RefusalKind = "unadded"

	// RefusalAccepted reports a start, a record or a close of a task that is
	// already done. The acceptance stands, so a second close would record a
	// second one over it, a record would replace an answer it was judged on, and
	// a start would leave the task done and hand its claim to whoever typed it,
	// which is the claim a retraction puts back to work.
	//
	// It is a kind of its own rather than RefusalUnclaimed because the two call
	// for different work. A task nobody holds is started, and a close of one may
	// be forced; this one has nothing to start or accept until its acceptance is
	// withdrawn, so no --force waives it (forceable). What the two have in
	// common, that nobody holds the task, is what Unlapsed goes on reporting.
	RefusalAccepted RefusalKind = "accepted"

	// RefusalRemoved reports a start, a record or a close of a task that was
	// taken off the board. Somebody decided nobody will do it, so work on it is
	// work no total would ever count, and the way to do it after all is to say
	// so with a restore.
	//
	// No --force waives it (forceable). It is raised in place of
	// RefusalUnclaimed for RefusalAccepted's reason: a task nobody holds is
	// started, and a start is refused here too.
	RefusalRemoved RefusalKind = "removed"

	// RefusalIncomplete reports a task whose definition says nothing about
	// what finishing it means. A task with no acceptance criteria is refused a
	// start, because nobody has written down what finishing it would mean, and
	// refused a close, because there is nothing for the evidence to answer.
	//
	// Both gates raise it under the one name, and each asks it: an override of
	// it does not carry (carries). It is about this task's own definition, and
	// the expectation between the start and the close is that somebody wrote
	// the criteria -- which the close is there to check. A waiver that carried
	// let a task with no criteria at all reach `done` in two commands, the
	// start's own brief printing the acceptance gate's refusal of it and the
	// close then accepting; nothing else stands in the way either, a task with
	// no criteria raising no `uncovered` for anything to catch.
	RefusalIncomplete RefusalKind = "incomplete"

	// RefusalBlocked reports one dependency that is not done, and there is one
	// refusal per dependency. Naming it is what keeps a force past one
	// dependency from quietly covering the next.
	//
	// It is one of the facts an override carries. Waiving it settles that this
	// work goes ahead without that task being done, which is as true of the work
	// at its acceptance as at its start, so a later gate re-asking it is the tool
	// forgetting a decision somebody recorded with a reason (carries).
	RefusalBlocked RefusalKind = "blocked"

	// RefusalConflict reports one task in progress that this one conflicts with,
	// and there is one refusal per task. It is a kind of its own because the two
	// call for different work: a blocked task waits for the other to be DONE, and
	// this one only for nobody to be working on it, which a stop answers as well
	// as a close.
	//
	// The start gate alone raises it, a conflict being about two tasks worked on
	// at once and an acceptance being how that ends. Every start asks it but that
	// of work that has merged, and an override of it reaches no later one
	// (carries).
	RefusalConflict RefusalKind = "conflict"

	// RefusalViolated reports an edge that is broken the moment it exists: a
	// dependency declared on a task that is not done, by a task whose own work
	// has already begun. Before this it was accepted in silence and bit at the
	// close, which is the far end of the board from the line that caused it.
	//
	// It is a different fact from RefusalBlocked, and that is load-bearing.
	// Blocked is a standing condition -- this task waits on that one -- which
	// both gates ask about. This is a fact about the act of declaring the edge,
	// which no reading of the board can raise: nothing on a board says which
	// edge somebody is about to write, so an override of this never appears
	// among the overrides a gate is still raising the refusal for (Unlapsed).
	// Were the two one fact, declaring a late dependency would waive the
	// acceptance gate's own blocked refusal as well, and a dependency added to
	// work already under way would gate nothing at all -- the opposite of what
	// it is for.
	//
	// Declaring a conflict between two tasks both in progress raises it too, for
	// the same fact about the other relation: what is being declared is already
	// broken (ConflictRefusals).
	RefusalViolated RefusalKind = "violated"

	// RefusalUndeclared reports a dependency on a task the board does not
	// hold, naming it. It is a kind of its own rather than a blocked
	// dependency because the two call for different work: a blocked one is
	// waited for, and this one is a line to correct.
	//
	// Such an edge never opens -- a dependency is satisfied when the task it
	// names is done, and no status answers for an id nothing declares -- so a
	// task behind one is blocked for ever, and reporting it as `blocked:BC-99`
	// sent its reader to look up the progress of a task that does not exist.
	//
	// Writing one is refused (Board.Validate), so a board reaches this only
	// through a log written by something other than these verbs. It is still
	// forceable, and it lapses the way every other refusal does.
	RefusalUndeclared RefusalKind = "undeclared"

	// RefusalClaimed reports a claim that stands, naming the claimant for the
	// same reason: an override of one agent's stale claim is not an override
	// of the next agent's live one.
	RefusalClaimed RefusalKind = "claimed"

	// RefusalUnclaimed reports an act on a task nobody is working on. It is the
	// acceptance gate's first question -- without it a draft with no criteria
	// is closable by no results, which routes around the criteria question and
	// every dependency at once -- and `record` asks the same question, so that
	// the two verbs agree about what a result is recorded against
	// (RecordRefusals).
	//
	// Both verbs raise the one fact and each asks it: an override of it does not
	// carry, as RefusalIncomplete's does not (carries). Waiving "record a result
	// against work nobody holds" is not waiving "accept work nobody did", which
	// is two judgments however alike the sentence. One name is what keeps the
	// two verbs agreeing about what a claim IS; what each of them does about a
	// waiver of it is its own act.
	RefusalUnclaimed RefusalKind = "unclaimed"

	// RefusalUncovered reports an acceptance criterion nothing has answered, or
	// nothing since the task was last retracted, naming it. The name is the
	// criterion's own, which is what makes the refusal readable --
	// `uncovered:scripts` -- and what an override records.
	RefusalUncovered RefusalKind = "uncovered"
)

// refusalKinds is the whole domain of RefusalKind. The constant block above is
// the source; a kind added there and left out here is caught when the package
// loads, because the one table keyed by kind has to answer for every one.
var refusalKinds = []RefusalKind{
	RefusalUnadded, RefusalAccepted, RefusalRemoved, RefusalIncomplete, RefusalBlocked,
	RefusalConflict, RefusalViolated, RefusalUndeclared, RefusalClaimed, RefusalUnclaimed, RefusalUncovered,
}

// carries answers, per kind, whether an override recorded over a refusal still
// covers that refusal when a LATER act raises it.
//
// THE PRINCIPLE, and it is not "is it the same fact": a waiver carries when it
// settled something about THE WORK, which a later gate can only ask about again,
// and is asked again when it settled something about THE MOMENT one act was made
// in, which a later act does not share.
//
// A dependency forced past is the first. What was decided is that this work goes
// ahead without that task being done, and the acceptance is of the same work, so
// a gate that re-asked it would be the tool forgetting a decision somebody
// already recorded with a reason -- which is what made an implementer who forced
// past `blocked:V21` at the start meet the identical sentence again at the close,
// under a second name.
//
// Everything else is the second: who was working on what, or how far the task had
// got, when somebody acted. Both move between one act and the next, and the gate
// is there to look at where they are now. Waiving "I may begin before anybody wrote down what
// finishing this means" is not waiving "accept this with nothing defining
// acceptance", and a table that let it was a task reaching `done` in two
// commands with no criteria at all -- with the start's own brief printing the
// acceptance gate's refusal of it, and the close then accepting (owner,
// 2026-12-21). The same shape, exactly, for a claim: waiving "record a result
// against work nobody holds" is not waiving "accept work nobody did".
//
// It is one table rather than a rule each verb applies, because a waiver that
// widened for one verb and not another is the defect this replaced, in a second
// place. It is total over the kinds and checked when the package loads, for the
// fold's reason doubled: a kind nobody answered for would not be a status
// reported wrongly but a waiver silently wider than anybody decided.
var carries = map[RefusalKind]bool{
	// Another task is not done, or the edge names no task at all. Going ahead
	// without it is a decision about the work, and both gates ask about that same
	// work (dependencyRefusals).
	RefusalBlocked:    true,
	RefusalUndeclared: true,

	// Another task is being worked on at this moment, and what was decided is
	// that the two may overlap this once. The only act that asks again is a later
	// start, by whoever takes this task over and against whatever the other is
	// doing by then: a waiver that reached it would let two people into the same
	// code with neither having decided to be there.
	RefusalConflict: false,

	// Nobody wrote down what finishing this task means. The expectation between
	// the start and the close is that somebody did, and the close is where that
	// is checked.
	RefusalIncomplete: false,

	// Nobody is working on the task. Recording an answer against unheld work and
	// accepting unheld work are two judgments.
	RefusalUnclaimed: false,

	// Somebody else's claim stands. An override of one agent's stale claim is
	// not an override of the next agent's live one -- which is what
	// RefusalClaimed is named for its claimant to say, and which a waiver
	// outliving the act would have contradicted.
	RefusalClaimed: false,

	// A criterion nothing answers. An acceptance withdrawn and made again is a
	// second judgment, and the expectation in between is that the criterion got
	// an answer.
	RefusalUncovered: false,

	// The edge is broken on arrival. It is a fact about the act of declaring
	// one, so no later act raises it at all; this is the answer that says a
	// re-declaration after an undepend is its own decision (RefusalViolated).
	RefusalViolated: false,

	// The board holds no such task, and no --force waives that at all
	// (forceable), so this answers for one name only: an override an older
	// binary recorded over it. The honest answer is that it carries nothing,
	// there being no act on a task that does not exist for it to cover.
	RefusalUnadded: false,

	// The task is already accepted, and no --force waives that either, so there
	// is no override of it to carry.
	RefusalAccepted: false,

	// The task was taken off the board, which no --force waives either.
	RefusalRemoved: false,
}

// forceability is what --force may do about a refusal of one kind.
type forceability struct {
	// waivable reports that --force may record an override of this kind.
	waivable bool

	// instead is the act that gets past the fact where no override can, and it
	// is the sentence such a refusal answers a --force with. It is set exactly
	// where waivable is false, which init checks: a refusal nothing waives has
	// to be able to say what does, or the hatch closes on a reader with nowhere
	// to go.
	instead string
}

// forceable answers, per kind, whether --force may waive a refusal of that kind
// at all.
//
// IT IS A DIFFERENT QUESTION FROM carries, asked about the same kind. That one
// is how far a waiver reaches once it is recorded; this one is whether there was
// ever anything to record. A kind nothing can waive has no reach to answer for,
// and reading the two as one is what left `unadded` forceable.
//
// THE PRINCIPLE: an override is an exception somebody means, and it lets
// through an act a gate is holding up. So there has to be a judgment to take it
// to, and an act for it to let through. Three facts leave one of those missing.
// `unadded` says the board holds no such task, so there is no judgment about it
// and no state for an exception to stand on. `accepted` says the task is done,
// so there is no act: accepting it again changes nothing, and work on it is
// over until the acceptance is withdrawn, which is retract's act and carries its
// own reason. It is the reason Retract gives for its own refusal, met from the
// other side. `removed` says the task was taken off the board: an exception
// would put a claim on it that no total counts and no reader sees, and saying it
// is to be done after all is restore's act, which carries its own reason too.
//
// Forcing `unadded` wrote the board a row for a task nobody added -- claimed, counted
// in the totals, no title, `forced_over: [unadded, incomplete]` -- and a later
// `add` of the same id folded it to a draft without clearing the mark, so a task
// that was only ever a typo wore `!forced` for the life of the board (owner,
// 2026-12-21). The design had already called the waiver incoherent and kept it
// anyway, which is a description of a defect and not a justification for one.
// The way past a task the board does not hold is `add`, the one act that makes a
// task exist.
//
// Only the start gate reaches `unadded`. `close`, `record` and `depend` on a task
// the board does not hold are refused by Board.Validate before a gate is asked,
// which is a malformed call rather than a refusal anybody can force past
// (board.go, (*working).defined), and Start is the one verb that does not ask it.
// The answer is per KIND regardless, for carries' reason: a rule each verb
// applied is how one gate comes to be waivable where another is not.
//
// It is total over the kinds and checked when the package loads, for the fold's
// reason doubled again: a kind nobody answered for would be a gate quietly
// waivable rather than a status reported wrongly.
var forceable = map[RefusalKind]forceability{
	// Each of these holds up an act on a task the board holds, that nobody has
	// accepted and nobody has removed, so each is a judgment an override can
	// except. What a waiver of one REACHES afterwards is the separate question
	// (carries).
	RefusalIncomplete: {waivable: true},
	RefusalBlocked:    {waivable: true},
	RefusalConflict:   {waivable: true},
	RefusalUndeclared: {waivable: true},
	RefusalClaimed:    {waivable: true},
	RefusalUnclaimed:  {waivable: true},
	RefusalUncovered:  {waivable: true},
	RefusalViolated:   {waivable: true},

	// The board holds no such task, so there is no judgment to take an
	// exception to and nothing for the exception to be recorded against.
	RefusalUnadded: {instead: "the way past is add, which is the one act that makes a task exist"},

	// The acceptance stands, so there is no act for an exception to let through.
	RefusalAccepted: {instead: "the way past is retract, which is what withdraws an acceptance"},

	// The task is off the board, so there is no work for an exception to let
	// through.
	RefusalRemoved: {instead: "the way past is restore, which is what puts a task back on the board"},
}

func init() {
	for _, kind := range refusalKinds {
		if _, ok := carries[kind]; !ok {
			panic(fmt.Sprintf("task: nothing says whether an override of %q carries to a later act", kind))
		}
		answer, ok := forceable[kind]
		if !ok {
			panic(fmt.Sprintf("task: nothing says whether a --force waives %q", kind))
		}
		if answer.waivable && answer.instead != "" {
			panic(fmt.Sprintf("task: a --force waives %q, so nothing else is the way past it", kind))
		}
		if !answer.waivable && answer.instead == "" {
			panic(fmt.Sprintf("task: no --force waives %q, and nothing says what gets past it instead", kind))
		}
	}
	if len(carries) != len(refusalKinds) {
		panic(fmt.Sprintf("task: the carry table holds %d answers for %d kinds, so one of them names a kind that does not exist",
			len(carries), len(refusalKinds)))
	}
	if len(forceable) != len(refusalKinds) {
		panic(fmt.Sprintf("task: the force table holds %d answers for %d kinds, so one of them names a kind that does not exist",
			len(forceable), len(refusalKinds)))
	}
}

// Carries reports whether an override recorded under this refusal's name covers
// the same fact when a later act raises it. The name is what the log holds, so
// this reads the kind out of it (Refusal.Name).
//
// It is exported for the one reader that has names and not refusals: the brief,
// which lists the overrides standing on a task and must not let a reader take a
// name in that list for a gate that will not ask again (cli/brief.go,
// writeExceptions). Printing the two alike is how the hole above was read as
// correct.
//
// A name this binary raises no refusal under carries nothing, which is the
// honest answer for one an older binary wrote: it covers no refusal any gate
// raises now (design, "The escape hatch").
func Carries(refusal string) bool {
	kind, _, _ := strings.Cut(refusal, refusalSep)
	return carries[RefusalKind(kind)]
}

// Refusal is one reason a gate said no.
type Refusal struct {
	Kind RefusalKind

	// Subject is what makes a refusal specific where its kind alone does not:
	// the dependency holding the task, the actor whose claim stands, the
	// criterion nothing answered. It is empty where the refusal is about the
	// task itself.
	Subject string

	// Msg is the sentence somebody reads. Nothing compares it.
	Msg string
}

// Name is the refusal's identity: what an override records and what a later
// gate compares. It is built from the frozen parts only, never from Msg, whose
// wording stays free to improve.
//
// It names the FACT and not the act that met it. Two gates asking one question
// -- is this dependency done, has anybody written down what finishing this
// means, is anybody working on it -- raise one refusal with one name, so one
// judgment is one exception to record rather than one per gate. The act used to
// be the name's first part, and what the act is, is wording (op, refusing).
//
// The name is not what decides whether a recorded override reaches a later act.
// That is what the fact is about, and it is answered once, by kind (carries).
func (r Refusal) Name() string {
	if r.Subject == "" {
		return string(r.Kind)
	}
	return string(r.Kind) + refusalSep + r.Subject
}

// Unwaivable is the one sentence that says no --force reaches this refusal, and
// what gets past it instead. It is empty for every refusal a --force waives,
// which is all but three of them (forceable).
//
// It is said wherever such a refusal is printed, for the reason every reading of
// an override says how far that override reaches: a reader is told to copy the
// name in the parentheses into --force, so a name that is not to be copied has
// to say so where it is read rather than only when the force is refused
// (cli/brief.go, writeRefusals; design, "What a waiver reaches").
func (r Refusal) Unwaivable() string {
	if instead := forceable[r.Kind].instead; instead != "" {
		return "no --force waives it: " + instead
	}
	return ""
}

// String is the refusal as a line of output: the sentence first, then the name
// an override records it under, so reading what a force waived is a comparison
// rather than a guess.
//
// The sentence goes through Safe, because it carries a criterion's text, which
// is free-form and read out of the log -- and the log is a branch people push
// to (status.go, THE RULE). The name does not, and does not need to: it is
// what a force quotes back verbatim, and every part of it is an id, an actor
// or a criterion's name, which the decoder refuses unless it is printable and
// free of the separator (event.go, Event.validate). That is a guarantee rather
// than an assumption a print site makes.
func (r Refusal) String() string { return fmt.Sprintf("%s (%s)", Safe(r.Msg), r.Name()) }

// Folded is the log as one read saw it: the tip the read was taken at, and the
// board its events folded to.
//
// The two travel together because a gate decides against the board and appends
// at the tip. A decision folded from one read but appended at whatever the
// branch holds now is exactly the race the compare-and-swap exists to catch
// (log.go, (*Log).AppendAt), so the fields are unexported: a caller able to
// set a tip beside a board it did not come from could hand a gate a decision
// about a log that no longer exists.
type Folded struct {
	tip   string
	board Board
}

// FoldLog reads the log and folds it into the board every gate decides
// against.
//
// A log that is not whole is an error here and no gate runs. Read answers with
// the events it could read beside the refusals, which is right for a report
// and wrong for a decision: a task could read unstarted because the start is
// the one line that would not decode.
func FoldLog(l *Log) (Folded, error) {
	events, err := l.Read()
	if err != nil {
		return Folded{}, err
	}
	return Folded{tip: l.Tip(), board: Fold(events)}, nil
}

// NewFolded is a board and the tip it was read at, for a caller that has
// already read the log and does not want to read it twice.
func NewFolded(tip string, board Board) Folded { return Folded{tip: tip, board: board} }

// Tip is the commit the read was taken at, and so the tip a gate's append is
// made against.
func (f Folded) Tip() string { return f.tip }

// Board is what the log said about every task it holds events for.
func (f Folded) Board() Board { return f.board }

// StartRefusals is every reason the start gate refuses to take up a task. An
// empty list is a start the gate allows.
//
// It is exported because it is the whole of the gate's judgment and three
// callers need it: Start, which refuses on it or waives it; `next`, which lists
// what it refuses nothing of; and the brief, which reports it.
//
// Every reason is listed rather than the first, and --force waives all of them
// at once: an implementer meeting three of them needs all three in front of it
// rather than one per round trip, and used to have to name one per invocation.
// What it waives is what is standing in front of THIS act; what a waiver reaches
// afterwards is carries. A start of a task the board does not hold, of one
// already accepted, and of one that was removed is refused with or without the
// flag (forceable).
// The order runs from the reasons a reader can do nothing about to the ones
// they can: that the task is not on the board, is already done or was removed,
// that nobody said what finishing it means, what it waits for, what it conflicts
// with that is in progress, and who holds it.
func StartRefusals(b Board, id string) []Refusal {
	var out []Refusal
	if !b.Declares(id) {
		out = append(out, Refusal{Kind: RefusalUnadded, Msg: fmt.Sprintf(
			"the board holds no task %s, so there is nothing to start", id)})
	}
	switch b.Status(id) {
	case StatusDone:
		out = append(out, alreadyAccepted(id, "start"))
	case StatusRemoved:
		out = append(out, wasRemoved(id, "start"))
	}
	if def, _ := b.Def(id); len(def.Criteria) == 0 {
		out = append(out, Refusal{Kind: RefusalIncomplete, Msg: id +
			" carries no acceptance criteria, so nobody has written down what finishing it means"})
	}
	out = append(out, dependencyRefusals(b, id)...)
	for _, with := range b.HeldByConflict(id) {
		out = append(out, Refusal{Kind: RefusalConflict, Subject: with, Msg: fmt.Sprintf(
			"%s conflicts with %s, which is in progress under %s", id, with, claimantName(b.State(with).Claimant))})
	}
	// A live claim is what StatusInProgress means, and it is the predicate
	// rather than a claimant on the state: the fold keeps the claimant of a
	// task that has since merged, and starting a merged task is the acceptance
	// path for work somebody else shipped (fold.go, the {StatusShipped,
	// Started} rule).
	if st := b.State(id); st.Status == StatusInProgress {
		out = append(out, Refusal{Kind: RefusalClaimed, Subject: st.Claimant, Msg: fmt.Sprintf(
			"%s is already being worked on by %s", id, claimantName(st.Claimant))})
	}
	return out
}

// startStanding is what a start of the task would be refused over now: every
// refusal the gate raises that no recorded override covers.
//
// Start refuses on it and `next` lists the tasks it is empty for, so what the one
// names the other takes. A second account of what can be started is how the two
// would come to disagree.
func startStanding(b Board, id string) []Refusal {
	return notOverridden(StartRefusals(b, id), b.State(id).ForcedOver)
}

// CloseRefusals is every reason the acceptance gate refuses to accept a task:
// whether there is work in progress to accept, whether anybody wrote down what
// accepting it would mean, what the acceptance waits for, and whether every
// criterion has an answer.
//
// The results of the act in hand are counted as answers. `close -f` is
// shorthand for recording the rest and accepting in one act, so a criterion
// this close answers is covered; what is refused is a criterion nothing in the
// log and nothing in the act answers. Pass none to ask what the board alone
// says, which is what Unlapsed and a report do.
//
// An answer from before the task's latest retraction is none (Board.Answer): the
// acceptance given on it was found wrong, and the next has to be given on
// somebody having looked again.
//
// A task already accepted is refused as that and not as unclaimed, as is a
// removed one, and the rest of the list is still asked: Unlapsed reads it to say
// which of the overrides an acceptance was made over still hold.
//
// `uncovered` is one --force waives: the way past a criterion nobody answered is
// an answer, which the log keeps and a reader can weigh, and the hatch is there
// for the task whose criterion has stopped being answerable at all.
func CloseRefusals(b Board, id string, recording []Result) []Refusal {
	var out []Refusal
	if !b.Declares(id) {
		out = append(out, Refusal{Kind: RefusalUnadded, Msg: fmt.Sprintf(
			"the board holds no task %s, so there is nothing to accept", id)})
	}
	// A close is made against work in progress, which is what keeps a draft
	// with no criteria from being closable by no results: there is nothing to
	// accept. It is the status and not a claimant on the state, as in
	// StartRefusals: the fold keeps the claimant of a task that has since
	// merged or been accepted (fold.go, State.Claimant).
	switch status := b.Status(id); status {
	case StatusInProgress:
	case StatusDone:
		out = append(out, alreadyAccepted(id, "accept"))
	case StatusRemoved:
		out = append(out, wasRemoved(id, "accept"))
	default:
		out = append(out, Refusal{Kind: RefusalUnclaimed, Msg: fmt.Sprintf(
			"%s is %s and nobody is working on it, so there is no work to accept", id, statusName(status))})
	}
	def, _ := b.Def(id)
	if len(def.Criteria) == 0 {
		out = append(out, Refusal{Kind: RefusalIncomplete, Msg: id +
			" carries no acceptance criteria, so there is nothing for the evidence to answer"})
	}
	out = append(out, dependencyRefusals(b, id)...)
	for _, c := range def.Criteria {
		if answeredBy(recording, c.Name) {
			continue
		}
		if _, answered := b.Answer(id, c.Name); answered {
			continue
		}
		msg := fmt.Sprintf("nothing answers the criterion %q of %s: %s", c.Name, id, normalized(c.Text))
		if b.Outdated(id, c.Name) {
			msg = fmt.Sprintf("no answer to the criterion %q of %s since the retraction: %s", c.Name, id, normalized(c.Text))
		}
		out = append(out, Refusal{Kind: RefusalUncovered, Subject: c.Name, Msg: msg})
	}
	return out
}

// closeStanding is what a close recording these results would be refused over now,
// as startStanding is for a start. Close refuses on it, and `next` asks it whether
// work in progress can end.
func closeStanding(b Board, id string, recording []Result) []Refusal {
	return notOverridden(CloseRefusals(b, id, recording), b.State(id).ForcedOver)
}

// alreadyAccepted is the refusal start, record and close raise about a task that
// is done, naming what there is nothing left to do.
func alreadyAccepted(id, act string) Refusal {
	return Refusal{Kind: RefusalAccepted, Msg: fmt.Sprintf(
		"%s is already accepted, so there is nothing to %s", id, act)}
}

// wasRemoved is the refusal the same three raise about a task taken off the
// board.
func wasRemoved(id, act string) Refusal {
	return Refusal{Kind: RefusalRemoved, Msg: fmt.Sprintf(
		"%s was removed from the board, so there is nothing to %s", id, act)}
}

// RecordRefusals is every reason a result may not be recorded against a task:
// whether there is work in progress to record it against. It is the acceptance
// gate's first question asked at the earlier moment, and it is the whole of the
// list: a task already accepted is refused as that, a removed one as that, and
// any other nobody is working on as unclaimed.
//
// Nothing else record could ask belongs here. A dependency that is not done, a
// criterion nobody has written, an answer that contradicts yesterday's: none of
// them is a reason to hold back an answer somebody already has, which would
// make the honest act the awkward one and push the evidence back to close time,
// against trees that have since moved (Record). What the answers add up to is
// the acceptance gate's question and is asked once, there.
//
// The refusal is the one the acceptance gate raises, under the one name both
// verbs' question has: whether anybody is working on the task is one fact
// (RefusalUnclaimed), and so are whether it is accepted (RefusalAccepted) and
// whether it was removed (RefusalRemoved). One name is not one waiver --
// unclaimed does not carry, because accepting work nobody did is a judgment of
// its own (carries) -- and the name is what keeps the two verbs agreeing about
// what a claim IS.
func RecordRefusals(b Board, id string) []Refusal {
	var out []Refusal
	// The status and not a claimant on the state, as in CloseRefusals: the
	// fold keeps the claimant of a task that has since merged or been accepted
	// (fold.go, State.Claimant).
	switch status := b.Status(id); status {
	case StatusInProgress:
	case StatusDone:
		out = append(out, alreadyAccepted(id, "record a result against"))
	case StatusRemoved:
		out = append(out, wasRemoved(id, "record a result against"))
	default:
		out = append(out, Refusal{Kind: RefusalUnclaimed, Msg: fmt.Sprintf(
			"%s is %s and nobody is working on it, so there is no work to record a result against", id, statusName(status))})
	}
	return out
}

// DependRefusals is every reason an edge may not be declared: one per
// dependency the act names that is not done, where the task declaring it has
// already begun its own work.
//
// It asks about the ACT rather than about where a task stands, as
// ConflictRefusals does and no other gate, and that is why it takes the
// dependencies as an argument: nothing on the board says which edge somebody is
// about to write, so no reading of a task reports this in advance and `show`
// cannot carry it.
//
// A task nobody has begun work on is refused nothing. An edge declared there
// holds the task, which is the whole of what a dependency is for; one declared
// by a task already in progress, merged or accepted is broken the moment it
// exists, because that task is already past the gate the edge would have held
// it at. begun is the predicate, as it is for a retraction's dependents, and
// one question has one answer in one place (StartedDependents).
//
// An edge to an id the board does not declare never reaches here: the board
// refuses it outright and that is a malformed call rather than a gate's answer
// (board.go, working.declared).
func DependRefusals(b Board, id string, on []string) []Refusal {
	if !begun(b.Status(id)) {
		return nil
	}
	var out []Refusal
	for _, dep := range on {
		if b.Status(dep) == StatusDone {
			continue
		}
		out = append(out, Refusal{Kind: RefusalViolated, Subject: dep, Msg: fmt.Sprintf(
			"%s is %s and would wait on %s, which is %s, so the edge is broken on arrival",
			id, statusName(b.Status(id)), dep, statusName(b.Status(dep)))})
	}
	return out
}

// ConflictRefusals is every reason a conflict may not be declared: one per task
// the act names that is in progress, where the task declaring it is too.
//
// It is DependRefusals' question about the other relation, and like that one it
// is about the act: the two are already doing what the conflict says they may
// not. Both must be in progress, because that is all a conflict forbids. One
// that merged or was accepted has done its part, and declaring the conflict then
// holds whichever of the two is started next.
func ConflictRefusals(b Board, id string, with []string) []Refusal {
	if b.Status(id) != StatusInProgress {
		return nil
	}
	var out []Refusal
	for _, other := range with {
		if b.Status(other) != StatusInProgress {
			continue
		}
		out = append(out, Refusal{Kind: RefusalViolated, Subject: other, Msg: fmt.Sprintf(
			"%s and %s are both in progress, so the conflict is broken on arrival", id, other)})
	}
	return out
}

// dependencyRefusals is what a task waits for.
//
// Both gates ask the same question, which is the whole of what collapsing the
// dependency's gate dimension means: a dependency holds the start of a task
// and its acceptance alike, and a task that may not start may not be accepted
// either. One question, so one refusal name -- and the one question in this
// program whose answer no act on this task can move, so an override of it is
// the one kind that reaches the later gate (carries).
func dependencyRefusals(b Board, id string) []Refusal {
	var out []Refusal
	for _, on := range b.Unresolved(id) {
		if !b.Declares(on) {
			out = append(out, Refusal{Kind: RefusalUndeclared, Subject: on, Msg: fmt.Sprintf(
				"%s depends on %s, which the board does not hold, so the edge names no task and can never open", id, on)})
			continue
		}
		out = append(out, Refusal{Kind: RefusalBlocked, Subject: on, Msg: fmt.Sprintf(
			"%s waits on %s, which is %s", id, on, statusName(b.Status(on)))})
	}
	return out
}

// answeredBy reports whether the results of the act in hand answer a criterion.
func answeredBy(results []Result, criterion string) bool {
	return slices.ContainsFunc(results, func(r Result) bool { return r.Criterion == criterion })
}

// ErrNothingToForce reports a --force on an act the gate refused nothing about.
//
// It is the caller's mistake rather than a refusal: a gate that said nothing
// cannot have been overridden, and answering it with ErrRefused would put a
// flag nobody needed on the footing the exit-code contract keeps for an unmet
// gate. The act is not carried out, because a flag the call cannot act on is
// refused rather than ignored -- and a --force that waived nothing while the
// act succeeded would leave whoever typed it believing an override is in the
// log.
var ErrNothingToForce = errors.New("nothing was refused, so there is nothing to override")

// Force is the override an act carries: the reason --force was given with, or
// empty where it was not given at all.
//
// The reason is the flag's value rather than a flag beside it, so a force
// always carries one. There is no way to spell an override with no reason, and
// an exception nobody wrote a reason for is the one this design has never
// allowed (Stop, Retract).
//
// It is a type of its own rather than a string parameter so that it cannot be
// transposed with the actor or a reason beside it in a call.
type Force string

// given reports that the act was told to override. A reason of whitespace is no
// reason, so it is not an override; the layer that read the flag refuses that
// outright, and this is what keeps a caller of this package from writing one.
func (f Force) given() bool { return strings.TrimSpace(string(f)) != "" }

// cleared is what an act does about the refusals standing in front of it: it
// hands back the override events to append before the act's own, or the error
// the act answers with.
//
// Four answers, and the fifth combination is the ordinary one: nothing refused
// and no --force, which is no events and no error.
//
// A refusal no --force reaches is the fourth, and it refuses the act whole: the
// override and the act land together or not at all, so a batch that may not
// record one of its overrides records none of them and writes nothing
// (forceable). It is the GATE's refusal and not a usage error, because the
// board's answer about the task is the one it gave before the flag was typed --
// a flag that turned exit 1 into exit 2 for one unchanged board fact would tell
// a script the call was malformed when what happened is that the board said no.
// It is the gate's own sentence for the same reason, every refusal standing and
// not the one that stopped the force: the answer did not change, and what the
// reader needs is the note on the line saying that one of them is past no
// override (Refusal.Unwaivable).
//
// The override is one event per refusal waived, and every one of them carries
// the same reason. That is what keeps one commit to one event over a batch
// (log.go, AppendAt) and what makes State.ForcedOver a set of fact names a
// later gate can test for membership: a list on one event would have made
// waiving two facts one entry in that set rather than two.
func cleared(o op, id, actor string, force Force, refusals []Refusal) ([]Event, error) {
	switch {
	case !force.given() && len(refusals) == 0:
		return nil, nil
	case !force.given():
		return nil, refused(o, id, refusals)
	case len(refusals) == 0:
		return nil, fmt.Errorf("%w: %s refuses nothing about %s; run it again without --force",
			ErrNothingToForce, refusing(o), Safe(id))
	}
	if slices.ContainsFunc(refusals, func(r Refusal) bool { return !waivable(r.Kind) }) {
		return nil, refused(o, id, refusals)
	}
	reason := strings.TrimSpace(string(force))
	out := make([]Event, 0, len(refusals))
	for _, r := range refusals {
		out = append(out, Event{Task: id, Kind: Forced, Actor: actor, Reason: reason, Overrides: r.Name()})
	}
	return out, nil
}

// overridden names the refusals a set of override events waived, in the order
// the gate raised them, for the verb that reports what it did.
func overridden(events []Event) []string {
	if len(events) == 0 {
		return nil
	}
	names := make([]string, 0, len(events))
	for i := range events {
		names = append(names, events[i].Overrides)
	}
	return names
}

// Start records that actor has taken up a task, refusing wherever the start
// gate does.
//
// The gate is evaluated against the board d folded, and the append is made at
// the tip d was read at. That is what makes git's compare-and-swap the mutual
// exclusion between the agents rather than a patch over it: of two starts
// decided from one read exactly one lands, and the other is ErrLostRace with
// nothing written. The answer to losing is to read the log and decide again,
// never to retry the write (log.go, ErrLostRace).
//
// A refusal an override already on the task names is not a refusal here. That
// is what the escape hatch is for, and the override stays on the record either
// way: State.Forced is never cleared.
//
// --force waives whatever is left standing, records one override per refusal,
// and appends them with the start under the one compare-and-swap, so the
// exception and the act it permitted land together or not at all. The names it
// waived come back, because the verb that reports the start is the only thing
// that can say which refusals it was made over.
func Start(l *Log, d Folded, id, actor string, force Force) ([]string, error) {
	if err := named(id, actor); err != nil {
		return nil, err
	}
	overrides, err := cleared(opStart, id, actor, force, startStanding(d.board, id))
	if err != nil {
		return nil, err
	}
	def, _ := d.board.Def(id)
	// The pin is the obligations the start was made against, in the shape an
	// acceptance pins, so that the two are comparable and "the list that binds
	// is the one the implementer saw" has a mechanism behind it rather than
	// only a sentence.
	e := Event{
		Task: id, Kind: Started, Actor: actor,
		CriteriaPin: CriteriaPin(def.ID, def.Criteria),
	}
	return overridden(overrides), l.AppendAt(d.tip, append(overrides, e)...)
}

// Stop gives up the claim on a task: it goes back to being startable, and the
// same agent re-dispatched or another one can take it up again.
//
// It is a kind of its own rather than a retraction, because the two withdraw
// different things: a retraction withdraws an acceptance, and this withdraws
// the claim. An implementer dying mid-task is routine, so this path works with
// no force at all -- a force for the ordinary case is how an override becomes
// standard procedure in week one -- and a stop on work that has already merged
// leaves it merged and unaccepted rather than calling it startable (fold.go,
// unclaimed and letGo).
func Stop(l *Log, d Folded, id, actor, reason string) error {
	if err := named(id, actor); err != nil {
		return err
	}
	if strings.TrimSpace(reason) == "" {
		return errors.New("giving up a claim records why, and no reason was given")
	}
	if st := d.board.State(id); st.Claimant == "" || (st.Status != StatusInProgress && st.Status != StatusShipped) {
		return fmt.Errorf("%w: %s is %s and nobody holds it", ErrRefused, Safe(id), statusName(d.board.Status(id)))
	}
	return l.AppendAt(d.tip, Event{Task: id, Kind: Stopped, Actor: actor, Reason: reason})
}

// Record writes results for a task somebody is working on, refusing where there
// is no work to record them against.
//
// A result is recorded when it happens rather than assembled at the end: one
// assembled at close time is a claim about runs whose output nobody still has,
// against trees that have since moved, while one recorded as it happens names
// the tree it actually ran against.
//
// One refusal stands in front of it, and it is the acceptance gate's first
// question: a task nobody is working on has no work for a result to be about
// (RecordRefusals). The two verbs read the same file and differ only in what
// they do when the last criterion is answered, so a claim either binds both or
// binds neither, and the acceptance gate has asked for one since it was
// written. Everything else about the evidence is checked rather than judged:
// a result names a criterion the task declares, says something, and names a
// tree the repository holds if it names one at all. Nothing further is
// refused, because holding back an answer somebody has would make the honest
// act the awkward one, and the acceptance gate is where what the answers add
// up to is decided.
//
// The gate is asked in the shape Close asks it: after the call itself is
// checked, so a malformed one is not reported as a refusal somebody could force
// past (resolving); against the board d folded and over the overrides the task
// carries; and at the tip d was read at, so of two records decided from one
// read exactly one lands (log.go, ErrLostRace).
func Record(l *Log, d Folded, id, actor string, results []Result, force Force) ([]string, error) {
	if err := named(id, actor); err != nil {
		return nil, err
	}
	e := Event{Task: id, Kind: Recorded, Actor: actor, Results: results}
	if err := d.board.Validate([]Event{e}); err != nil {
		return nil, err
	}
	if err := resolving(l, id, results); err != nil {
		return nil, err
	}
	st := d.board.State(id)
	standing := notOverridden(RecordRefusals(d.board, id), st.ForcedOver)
	overrides, err := cleared(opRecord, id, actor, force, standing)
	if err != nil {
		return nil, err
	}
	return overridden(overrides), l.AppendAt(d.tip, append(overrides, e)...)
}

// resolving refuses a result naming a tree the repository does not hold.
//
// WHERE, and the design names the acceptance gate: "the acceptance gate checks
// that every criterion has an answer and that any tree named resolves". It is
// asked here instead, in both verbs that write a result and over the results
// the act carries, and that is the stronger reading of the same sentence. A
// tree recorded on Monday and found unresolvable at Friday's close is a late
// failure about an act four days old, and the log is append-only: the answer
// nobody can check stays in it, and the way past is another answer or a force.
// Asked at the door, no tree pitmaster ever wrote failed to resolve, so the
// gate's question is answered by construction -- which is the direction this
// design takes everywhere else.
//
// It is not asked again over the answers already in the log, and that is the
// deliberate half. A tree that resolved when it was written and has since been
// pruned is the repository changing under a record of what happened, not a
// mistake anybody made, and re-refusing it would hold the acceptance of a task
// whose evidence was good on the day for a reason nobody can now fix. It would
// also make the brief and `show` -- read-only verbs a person runs constantly --
// ask git once per answered criterion.
//
// WHAT KIND of refusal: the call being malformed, which is what ErrRejected
// means, and the same family as a result naming a criterion the task does not
// declare. A gate's refusal would be wrong in both directions. It would be
// forceable, and a force over "the object is not here" records an override of a
// fact rather than of a judgment; and it would be exit 1, which tells a script
// the board said no about a task, when what happened is that the file it was
// handed named something the repository has never held.
func resolving(l *Log, id string, results []Result) error {
	for _, r := range results {
		if r.Tree == "" {
			continue
		}
		held, err := l.holdsTree(r.Tree)
		if err != nil {
			return err
		}
		if !held {
			return fmt.Errorf("%w: the result for %q of %s names the tree %s, which this repository does not hold:"+
				" an answer whose referent nobody can check out is an answer nobody can weigh",
				ErrRejected, r.Criterion, Safe(id), Shown(r.Tree))
		}
	}
	return nil
}

// Close records a task accepted against its criteria, refusing wherever the
// acceptance gate does.
//
// The results it carries are recorded with the acceptance, which is what makes
// `close -f` shorthand for recording the rest and accepting in one act. The
// criteria that bind are the board's, and the acceptance pins them: criteria
// can be rewritten, and without the pin a rewrite would silently re-interpret
// a judgment already made.
//
// Nothing here judges an answer. `exit: 0` sits inside a result's data, which
// this package does not read, and `exit: 1` is as acceptable to the gate as
// `exit: 0`; what checks the answers is a person reading them before closing.
// The gate is bookkeeping, and the design says so rather than implying
// otherwise. The one part of a result it does check is the tree, which has to
// resolve in the repository -- not because a tree says the answer was good,
// but because an answer whose referent nobody can check out is an answer
// nobody can weigh (resolving).
//
// It records no reason, as Record does not and as Start does not. What an
// acceptance says is the results it carries, and prose about one belongs
// against the criterion it is about, inside that result's data; a reason filed
// loose beside them would be a second account of the same judgment, which
// nothing reads and which the design asks of no act but a withdrawal or an
// override (Stop, Retract, Force).
//
// As in Start, the gate is evaluated against the board d folded and the append
// is made at the tip d was read at, so of two closes decided from one read
// exactly one lands and the other is ErrLostRace with nothing written.
func Close(l *Log, d Folded, id, actor string, results []Result, force Force) ([]string, error) {
	if err := named(id, actor); err != nil {
		return nil, err
	}
	e := Event{Task: id, Kind: Closed, Actor: actor, Results: results}
	if err := d.board.Validate([]Event{e}); err != nil {
		return nil, err
	}
	// Before the gate, because this is the call being malformed and the gate's
	// answer is the board's: a close carrying a tree the repository does not
	// hold must not be reported as a refusal somebody could force past
	// (resolving).
	if err := resolving(l, id, results); err != nil {
		return nil, err
	}
	overrides, err := cleared(opClose, id, actor, force, closeStanding(d.board, id, results))
	if err != nil {
		return nil, err
	}
	def, _ := d.board.Def(id)
	e.CriteriaPin = CriteriaPin(def.ID, def.Criteria)
	return overridden(overrides), l.AppendAt(d.tip, append(overrides, e)...)
}

// Retraction is what one retraction reports.
//
// It is data a caller walks and not a sentence it parses: the reconciliation
// check reports a finding per dependent, so this is a seam between the two
// rather than output for a terminal.
//
// What the withdrawal did to the task's status is deliberately not in it. The
// fold owns the one level of undo a judgment can be withdrawn through and does
// not export the status it restores, so a caller reads the new status by folding
// the log again, as it does after every other verb.
type Retraction struct {
	// Task is the task whose judgment was withdrawn.
	Task string

	// Dependents is every task waiting on this one whose own work had already
	// started, as the read the retraction was decided against saw them. It is
	// empty in the ordinary case, where nothing had.
	Dependents []Dependent

	// Beside is every task in progress that this one conflicts with, where the
	// withdrawal put this one back in progress as well. No gate stands in front
	// of a retraction, so it can put two such tasks in progress together with
	// nobody having overridden anything.
	Beside []Dependent
}

// Dependent is one task a retraction's subject is reported beside: one that
// waits on it and had already started, or one it conflicts with.
type Dependent struct {
	Task string

	// Status and Claimant are the dependent's own, so that a reader can tell
	// work still under way from work that has already merged without asking
	// the board a second question.
	Status   Status
	Claimant string
}

// StartedDependents lists the tasks that depend on id and whose own work has
// begun: in progress, merged, or accepted.
//
// Merged and accepted count as begun, and that is the point of the list rather
// than a widening of it. A dependent that shipped on the strength of the
// judgment being withdrawn is the one somebody most needs to be told about,
// and a test for a live claim would pass over it. A task nobody has started is
// left out, there being no work done against the judgment and so nothing for
// anybody to decide.
//
// It is exported because the finding outlives the call: reconciliation reports
// one per dependent long after the retraction landed and from the log alone.
func StartedDependents(b Board, id string) []Dependent {
	var out []Dependent
	for _, dependent := range b.Dependents(id) {
		st := b.State(dependent)
		if !begun(b.Status(dependent)) {
			continue
		}
		out = append(out, Dependent{Task: dependent, Status: b.Status(dependent), Claimant: st.Claimant})
	}
	return out
}

// begun reports whether anybody has started work on a task, which is what
// makes it a dependent worth reporting.
func begun(s Status) bool {
	switch s {
	case StatusInProgress, StatusShipped, StatusDone:
		return true
	case statusUnadded, StatusDraft, StatusBlocked, StatusReady, StatusRemoved:
		return false
	default:
		return false
	}
}

// Retract withdraws a task's acceptance.
//
// The fold returns the task to the status it held before the judgment -- in
// the ordinary case the claim it was accepted from, which stands, so the
// claimant can put the work right, answer each criterion again and close.
//
// Only an accepted task has an acceptance to withdraw. Giving up a claim is
// Stop's act, with its own reason and its own message, and under every other
// status a Retracted event folds to no change at all -- which would put a
// withdrawal in the log that withdrew nothing.
//
// That refusal carries no name and no force can reach it, unlike the two
// gates'. A force lets somebody past a gate that is holding up work which
// ought to proceed; here there is no work to let past, because a task with no
// judgment has nothing to withdraw and the event would change nothing.
//
// Dependents are reported and never cascaded: unwinding work other agents
// started is worse than surfacing it, so the retraction succeeds, the
// dependents are left exactly as they are, and the judgment about them stays
// with a person. A task it conflicts with is reported the same way where the
// two are left in progress together, because holding the retraction back for one
// would leave standing a judgment somebody has said does not.
func Retract(l *Log, d Folded, id, actor, reason string) (Retraction, error) {
	if err := named(id, actor); err != nil {
		return Retraction{}, err
	}
	if strings.TrimSpace(reason) == "" {
		return Retraction{}, errors.New("withdrawing a judgment records why it no longer stands, and no reason was given")
	}
	if status := d.board.Status(id); status != StatusDone {
		return Retraction{}, fmt.Errorf("%w: %s is %s and holds no acceptance to withdraw: giving up a claim is the stop verb",
			ErrRefused, Safe(id), statusName(status))
	}
	if err := l.AppendAt(d.tip, Event{Task: id, Kind: Retracted, Actor: actor, Reason: reason}); err != nil {
		return Retraction{}, err
	}
	out := Retraction{Task: id, Dependents: StartedDependents(d.board, id)}
	if d.board.restoresTo(id) == StatusInProgress {
		for _, with := range d.board.Contending(id) {
			out.Beside = append(out.Beside, Dependent{
				Task: with, Status: StatusInProgress, Claimant: d.board.State(with).Claimant,
			})
		}
	}
	return out, nil
}

// Remove takes a task off the board, because nobody is going to do it.
//
// The task and everything recorded about it stay in the log. What the event
// changes is that the task is counted nowhere, that nothing may be started,
// recorded or accepted on it, and that nothing may come to depend on it, until
// a Restore says otherwise.
//
// Only a task nobody has begun can be removed. One somebody holds has a claim to
// give up first, which is Stop's act. One that has been accepted is work that
// happened, and taking it off the board would hide it from every total that is
// there to count it. One that a live task depends on would leave that task
// waiting for ever on something nobody will finish, so every such task is named.
//
// Work that has merged happened too, and nothing gets past that refusal: Retract
// withdraws an acceptance, and no act withdraws a merge. It is asked of the
// shipments the log holds (State.Merged) and not of the status, which a start
// moves off StatusShipped. It is asked ahead of the claim and the acceptance,
// whose messages name an act that would not help here.
//
// As with Retract's, none of these refusals has a name and no force reaches
// them. There is no gate to get past: each says that what the event would record
// is not so.
func Remove(l *Log, d Folded, id, actor, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New("removing a task records why nobody will do it, and no reason was given")
	}
	return moved(l, d, Event{Task: id, Kind: Removed, Actor: actor, Reason: reason}, func() string {
		state, status := d.board.State(id), d.board.Status(id)
		switch {
		case status == StatusRemoved:
			return Safe(id) + " is already removed"
		case state.Merged:
			return fmt.Sprintf("%s is %s, and removing it would hide work that has merged from every total: no verb takes merged work off the board",
				Safe(id), status)
		case status == StatusInProgress:
			return fmt.Sprintf("%s is %s and held by %s, so there is work under way: stop gives up the claim, and then it can be removed",
				Safe(id), status, claimantName(state.Claimant))
		case status == StatusDone:
			return fmt.Sprintf("%s is %s, and removing it would hide accepted work from every total: withdrawing an acceptance is the retract verb",
				Safe(id), status)
		}
		waiting := slices.DeleteFunc(d.board.Dependents(id), func(dependent string) bool {
			return d.board.Status(dependent) == StatusRemoved
		})
		if len(waiting) == 0 {
			return ""
		}
		return fmt.Sprintf("%s cannot be removed while these depend on it: %s; undepend drops the edge, or remove them first",
			Safe(id), strings.Join(waiting, ", "))
	})
}

// Restore puts a removed task back on the board, where its definition says: a
// draft, blocked or ready. What it is and the results recorded against it are as
// they were, the removal having changed neither.
//
// It is refused while a task it depends on is removed, naming every one, which
// is the other half of what Remove asks about its dependents: whichever of the
// two moves, no live task is left depending on a removed one.
func Restore(l *Log, d Folded, id, actor, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New("restoring a task records why somebody will do it after all, and no reason was given")
	}
	return moved(l, d, Event{Task: id, Kind: Restored, Actor: actor, Reason: reason}, func() string {
		if status := d.board.Status(id); status != StatusRemoved {
			return fmt.Sprintf("%s is %s and was not removed, so there is nothing to restore", Safe(id), statusName(status))
		}
		def, _ := d.board.Def(id)
		gone := slices.DeleteFunc(def.Dependencies, func(on string) bool {
			return d.board.Status(on) != StatusRemoved
		})
		if len(gone) == 0 {
			return ""
		}
		return fmt.Sprintf("%s cannot be restored while it depends on these, which are removed: %s; restore them first, or undepend drops the edge",
			Safe(id), strings.Join(spellings(d.board, gone), ", "))
	})
}

// moved is what taking a task off the board and putting it back share: the call
// itself is checked first, so a malformed one is not reported as a refusal; then
// why says what stands in the way, empty where nothing does; and the event is
// appended at the tip the board was read at.
func moved(l *Log, d Folded, e Event, why func() string) error {
	if err := named(e.Task, e.Actor); err != nil {
		return err
	}
	if err := d.board.Validate([]Event{e}); err != nil {
		return err
	}
	if no := why(); no != "" {
		return fmt.Errorf("%w: %s", ErrRefused, no)
	}
	return l.AppendAt(d.tip, e)
}

// Depend declares that a task waits on the ones it names, refusing an edge
// that is broken the moment it exists.
//
// It is here with Conflict rather than with the other definition verbs because
// the two of them ask a gate. What a task depends on is part of what it IS, so
// the event is a definition event and the board judges it as one -- a cycle, an
// edge to an id nothing declares, an edge the task already holds are all errors
// and no override reaches them (board.go, Validate). What a gate answers for is
// the edge arriving on work that has already begun (DependRefusals), which is a
// question about where the task stands and not about what it is.
//
// The two are asked in that order, as Record and Close ask them: a malformed
// call must not be reported as a refusal somebody could force past.
//
// --force waives the edge's own refusals and records one override per
// dependency it waived, appended with the edge under one compare-and-swap. It
// waives `violated` and nothing else, so the acceptance gate still refuses the
// `blocked` the edge creates: the whole point of declaring a dependency on
// unfinished work is that the acceptance waits for it.
func Depend(l *Log, d Folded, id string, on []string, actor, reason string, force Force) ([]string, error) {
	if err := named(id, actor); err != nil {
		return nil, err
	}
	if len(on) == 0 {
		return nil, errors.New("a dependency names the task it is on, and none was named")
	}
	e := DependEvent(id, on, actor, reason)
	if err := d.board.Validate([]Event{e}); err != nil {
		return nil, err
	}
	st := d.board.State(id)
	standing := notOverridden(DependRefusals(d.board, id, on), st.ForcedOver)
	overrides, err := cleared(opDepend, id, actor, force, standing)
	if err != nil {
		return nil, err
	}
	return overridden(overrides), l.AppendAt(d.tip, append(overrides, e)...)
}

// Conflict declares that a task may not be in progress beside the ones it names,
// refusing a pair that already are.
//
// It asks the two questions Depend asks, in Depend's order and for its reasons:
// whether the board can take the conflict at all, which no override reaches, and
// then whether it is broken the moment it exists (ConflictRefusals). --force
// waives the second and nothing else, so a later start of either task meets the
// conflict like any other.
func Conflict(l *Log, d Folded, id string, with []string, actor, reason string, force Force) ([]string, error) {
	if err := named(id, actor); err != nil {
		return nil, err
	}
	if len(with) == 0 {
		return nil, errors.New("a conflict names the task it is with, and none was named")
	}
	e := ConflictEvent(id, with, actor, reason)
	if err := d.board.Validate([]Event{e}); err != nil {
		return nil, err
	}
	st := d.board.State(id)
	standing := notOverridden(ConflictRefusals(d.board, id, with), st.ForcedOver)
	overrides, err := cleared(opConflict, id, actor, force, standing)
	if err != nil {
		return nil, err
	}
	return overridden(overrides), l.AppendAt(d.tip, append(overrides, e)...)
}

// Unlapsed lists the overrides recorded on a task whose refusal a gate would
// raise again now. The rest have lapsed and are not reported.
//
// What it answers is whether the CONDITION the override was taken over still
// holds, and not whether the override still waives anything. Those are two
// questions since only some facts carry (carries), and this is the audit one:
// a force past "nobody wrote the criteria" is worth reporting while the
// criteria are still unwritten, however many gates will ask again. A reader of
// the list needs the other answer too, and Carries is what gives it; printing
// the two kinds alike is what let a task with no criteria read as closable.
//
// The gates in front of work under way are asked, record's and close's. The start
// gate is not. What it refuses about the task itself the acceptance gate refuses
// too, and the two kinds that are its own, who holds the claim and what else is in
// progress, are about one start: that start has landed, being appended with the
// override, and with it the override has done all it was for. Another claim by
// the same actor, or another overlap with the same task, is a fact somebody has
// yet to decide about, and listing the old override as standing would say it had
// been decided.
//
// DependRefusals and ConflictRefusals are not asked for a like reason: each is
// about something somebody is about to declare, which no board holds, so a
// `violated` override reads as lapsed from the moment it is recorded
// (RefusalViolated).
//
// Lapsing is what keeps the hatch from becoming the route. An override is
// recorded against the refusal it names, so a force past "V21 holds this" stops
// being reported the moment V21 is accepted, and the reconciliation check --
// which reports an unlapsed override -- goes quiet with nobody having to
// acknowledge anything.
//
// That a task's state once rested on an override does not lapse with it:
// State.Forced is never cleared, because an exception that disappears on the
// next ordinary event is an exception nobody can audit.
func Unlapsed(b Board, id string) []string {
	over := b.State(id).ForcedOver
	if len(over) == 0 {
		return nil
	}
	raised := slices.Concat(RecordRefusals(b, id), CloseRefusals(b, id, nil))
	// Nobody is working on a done task or a removed one either, and the gates
	// say so as accepted and as removed. The condition an unclaimed override was
	// taken over has not changed, so an acceptance of work nobody held goes on
	// being reported.
	if status := b.Status(id); status == StatusDone || status == StatusRemoved {
		raised = append(raised, Refusal{Kind: RefusalUnclaimed})
	}
	var standing []string
	for _, name := range over {
		if raises(raised, name) {
			standing = append(standing, name)
		}
	}
	return standing
}

// named refuses a call that does not say which task it is about or who is
// acting, or that spells either in a way the log will not hold. Both are usage
// errors rather than refusals: a gate cannot judge a task it was not given,
// and an event with no Actor records a transition nobody is attributable for,
// which is the whole of what Actor is for.
//
// The spelling rules are the reader's own, so that a gate cannot admit what
// the fold will refuse. The append checks them again -- it has to, being the
// one door every writer goes through -- and this one is here so that the
// refusal names the argument that is wrong before a log is read at all.
func named(id, actor string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("a gate decides about one task, and no task was given")
	}
	if strings.TrimSpace(actor) == "" {
		return errors.New("every event records who acted, and no actor was given")
	}
	if err := ValidID(id); err != nil {
		return err
	}
	return ValidActor(actor)
}

// notOverridden drops the refusals an override already recorded on the task
// covers. An override covers the refusal it names and no other, which is what
// makes a refusal name carrying its subject worth having: forcing past one
// dependency leaves the next one holding the task.
//
// It covers a refusal a LATER act raises only where the fact carries (carries).
// A waiver the current act makes does not come through here at all: the
// override and the act are appended together, so at the moment a gate runs the
// override does not exist yet and cleared is what waives what is standing. This
// is only ever about a decision somebody already recorded, which is why the
// question it asks is whether re-asking would be the tool forgetting that
// decision or the gate doing its job.
//
// It is the one place the question is asked, for every verb. A verb that
// decided for itself is how one waiver comes to be wider than another.
func notOverridden(refusals []Refusal, over []string) []Refusal {
	if len(over) == 0 {
		return refusals
	}
	standing := make([]Refusal, 0, len(refusals))
	for _, r := range refusals {
		if carriesKind(r.Kind) && slices.Contains(over, r.Name()) {
			continue
		}
		standing = append(standing, r)
	}
	return standing
}

// carriesKind is carries for a kind this package raised, where a kind with no
// answer is a defect here rather than something a log held: the kinds are
// frozen and the table is checked when the package loads.
func carriesKind(k RefusalKind) bool {
	answer, ok := carries[k]
	if !ok {
		panic(fmt.Sprintf("task: nothing says whether an override of %q carries to a later act", k))
	}
	return answer
}

// waivable is forceable for a kind this package raised, and it panics on one
// with no answer for carriesKind's reason: the kinds are frozen and the table
// is checked when the package loads, so a hole here is a defect in this package
// rather than something a log carried in.
func waivable(k RefusalKind) bool {
	answer, ok := forceable[k]
	if !ok {
		panic(fmt.Sprintf("task: nothing says whether a --force waives %q", k))
	}
	return answer.waivable
}

// raises reports whether one of the refusals goes by name.
func raises(refusals []Refusal, name string) bool {
	return slices.ContainsFunc(refusals, func(r Refusal) bool { return r.Name() == name })
}

// refused is the error a gate answers with when it will not act: every reason,
// each carrying the name an override records it under, and -- for a kind no
// override reaches -- what gets past it instead.
//
// It is the answer whether or not a --force was given. A force that named a
// refusal nothing waives changed nothing about the board, so it gets the gate's
// own sentence, and the note on the line is what says the flag reached none of
// it (cleared, Refusal.Unwaivable).
func refused(o op, id string, refusals []Refusal) error {
	lines := make([]string, 0, len(refusals))
	for _, r := range refusals {
		line := r.String()
		if note := r.Unwaivable(); note != "" {
			line += ", and " + note
		}
		lines = append(lines, line)
	}
	return fmt.Errorf("%w: %s refuses %s: %s", ErrRefused, refusing(o), Safe(id), strings.Join(lines, "; "))
}

// refusing names what said no, as a sentence somebody reads names it.
//
// The two gates go by the names the design gives them, "the start gate" and
// "the acceptance gate", which is what the brief has always called them
// (cli/brief.go, writeExceptions) and what a reader looking either up will
// find. A `close` refusal reported as "the close gate" was the one name in this
// program that appeared nowhere else.
//
// Record, depend and conflict are named for their verbs, because each asks one
// question at a moment of its own and more gates is not what this program has:
// record asks the acceptance gate's first question at the earlier moment
// (RecordRefusals), and the other two ask whether what the act declares is
// already broken (DependRefusals, ConflictRefusals).
func refusing(o op) string {
	switch o {
	case opStart:
		return "the start gate"
	case opClose:
		return "the acceptance gate"
	case opRecord, opDepend, opConflict:
		return string(o)
	default:
		return string(o)
	}
}

// claimantName names the holder of a claim for a message. An event with no
// Actor is one no verb of this package writes, and a sentence ending in "by "
// would read as a defect in the message rather than in the log.
func claimantName(actor string) string {
	if actor == "" {
		return "an actor the event did not record"
	}
	return actor
}

// statusName renders a status for a message, the zero one included: that one
// is a fact about the log rather than a state a task reaches (fold.go,
// Status).
func statusName(s Status) string {
	if s == statusUnadded {
		return "a task the board does not hold"
	}
	return string(s)
}
