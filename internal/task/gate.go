package task

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// A gate is a question asked at a moment, not a thing that is configured. The
// start gate asks whether every dependency is done and whether anybody has
// written down what finishing the task means; the acceptance gate asks whether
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
// escape hatch: a force names the refusal it overrides, the gate checks that
// the refusal is one it actually raised in that call, and the override lapses
// on its own once the gate stops raising it. A force over a refusal that never
// held could never stop holding either, which would be an override nothing
// could ever expire -- and an override that never expires becomes the standard
// route past a dead agent's claim.

// ErrRefused reports a gate that would not act. It is the exit-code contract's
// refusal, as against a usage error, so a caller can tell the two apart
// without reading the message.
var ErrRefused = errors.New("the gate refused")

// Op is the operation a refusal belongs to, which namespaces its name.
//
// It is not a dimension of anything a task declares. A dependency used to
// carry the operation it held -- starting or finishing -- and measured across
// the first consumer's 446 dependencies, none of them used the variant; what
// survives is that a refusal belongs to one operation, so that a force quoting
// a start refusal can neither satisfy the acceptance gate nor lapse against it.
//
// There are three operations and two gates. `start` and `close` are the gates'
// own, and `record` is the acceptance gate's first question asked at the
// earlier moment (RecordRefusals). What the values name is the act rather than
// the gate, because what an override must not reach past is the act it was
// written for: the same question refused to two verbs is two refusals, forced
// one at a time.
type Op string

const (
	// OpStart names the start gate's refusals.
	OpStart Op = "start"

	// OpRecord names the refusals record raises.
	OpRecord Op = "record"

	// OpClose names the acceptance gate's refusals.
	OpClose Op = "close"
)

// OpOf reads the operation a refusal belongs to out of the refusal's own name,
// whose first part is the verb that raised it: `start:blocked:T-7` is the start
// gate's, `close:uncovered:scripts` the acceptance gate's, and
// `record:unclaimed` the one a record raises.
//
// It is what lets a force quote the refusal and name the gate nowhere. Naming
// it twice is a second answer to a settled question, and the two disagree the
// moment somebody edits half of the command -- a force that then records an
// override of one gate's refusal, which the gate it meant will never find
// covered.
//
// A first part that is no operation this binary has is the caller's mistake
// rather than a refusal, for opRefusals' reason: answering a typo with
// ErrRefused would put it on the footing the exit-code contract keeps for an
// unmet gate. This package has no opinion about exit codes, so what marks it as
// usage is the caller.
func OpOf(refusal string) (Op, error) {
	name, _, found := strings.Cut(refusal, refusalSep)
	if !found {
		return "", fmt.Errorf("a refusal's name begins with the verb that raised it, and %s holds no %q:"+
			" quote it as show prints it, %s%sincomplete and the like",
			Shown(refusal), refusalSep, OpStart, refusalSep)
	}
	switch op := Op(name); op {
	case OpStart, OpRecord, OpClose:
		return op, nil
	default:
		return "", fmt.Errorf("%s begins with %s, and a refusal begins with %q, %q or %q",
			Shown(refusal), Shown(name), OpStart, OpRecord, OpClose)
	}
}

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
	RefusalUnadded RefusalKind = "unadded"

	// RefusalIncomplete reports a task whose definition says nothing about
	// what finishing it means. A task with no acceptance criteria is refused a
	// start, because nobody has written down what finishing it would mean, and
	// refused a close, because there is nothing for the evidence to answer.
	//
	// Both gates raise it, and each has to be forced separately. A task
	// started over a forced start:incomplete would otherwise be closable with
	// no results at all, there being nothing for the acceptance gate to check:
	// one force at start time would reach past the whole acceptance gate.
	RefusalIncomplete RefusalKind = "incomplete"

	// RefusalBlocked reports one dependency that is not done, and there is one
	// refusal per dependency. Naming it is what keeps a force past one
	// dependency from quietly covering the next.
	RefusalBlocked RefusalKind = "blocked"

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
	// Each verb raises it under its own Op and each has to be forced
	// separately, as RefusalIncomplete is across the two gates: an override
	// written to get a result recorded must not also let the acceptance past
	// the question, or one force would accept a task nobody ever claimed.
	RefusalUnclaimed RefusalKind = "unclaimed"

	// RefusalUncovered reports an acceptance criterion nothing has answered,
	// naming it. The name is the criterion's own, which is what makes the
	// refusal readable -- `close:uncovered:scripts` -- and what an override
	// quotes.
	RefusalUncovered RefusalKind = "uncovered"
)

// Refusal is one reason a gate said no.
type Refusal struct {
	// Op is the gate that refused, so that the acceptance gate's refusals and
	// the start gate's cannot be mistaken for one another in an Overrides
	// field.
	Op Op

	Kind RefusalKind

	// Subject is what makes a refusal specific where its kind alone does not:
	// the dependency holding the task, the actor whose claim stands, the
	// criterion nothing answered. It is empty where the refusal is about the
	// task itself.
	Subject string

	// Msg is the sentence somebody reads. Nothing compares it.
	Msg string
}

// Name is the refusal's identity: what a force quotes and what lapsing
// compares. It is built from the frozen parts only, never from Msg, whose
// wording stays free to improve.
func (r Refusal) Name() string {
	name := string(r.Op) + refusalSep + string(r.Kind)
	if r.Subject == "" {
		return name
	}
	return name + refusalSep + r.Subject
}

// String is the refusal as a line of output: the sentence first, then the name
// a force would have to quote, so overriding one is a copy rather than a guess.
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
// callers need it: Start, which refuses on it; Force, which checks that the
// refusal it is asked to override is one of these; and Unlapsed, which is how
// an override expires.
//
// Every reason is listed rather than the first. A force overrides one refusal
// at a time, so an implementer meeting three of them needs all three in front
// of it rather than one per round trip. The order runs from the reasons a
// reader can do nothing about to the ones they can: that the task is not on
// the board, that nobody said what finishing it means, what it waits for, and
// who holds it.
func StartRefusals(b Board, id string) []Refusal {
	var out []Refusal
	if !b.Declares(id) {
		out = append(out, Refusal{Op: OpStart, Kind: RefusalUnadded, Msg: fmt.Sprintf(
			"the board holds no task %s, so there is nothing to start", id)})
	}
	if def, _ := b.Def(id); len(def.Criteria) == 0 {
		out = append(out, Refusal{Op: OpStart, Kind: RefusalIncomplete, Msg: id +
			" carries no acceptance criteria, so nobody has written down what finishing it means"})
	}
	out = append(out, dependencyRefusals(b, OpStart, id)...)
	// A live claim is what StatusInProgress means, and it is the predicate
	// rather than a claimant on the state: the fold keeps the claimant of a
	// task that has since merged, and starting a merged task is the acceptance
	// path for work somebody else shipped (fold.go, the {StatusShipped,
	// Started} rule).
	if st := b.State(id); st.Status == StatusInProgress {
		out = append(out, Refusal{Op: OpStart, Kind: RefusalClaimed, Subject: st.Claimant, Msg: fmt.Sprintf(
			"%s is already being worked on by %s", id, claimantName(st.Claimant))})
	}
	return out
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
// It is one list and not two because every refusal here is one a force may
// name. A force is written before the close it clears the way for, so it
// carries no evidence of its own; the refusals it can reach are therefore the
// ones a gate raises from the board, and `uncovered` is one of them -- the way
// past a criterion nobody answered is an answer, which the log keeps and a
// reader can weigh, and the hatch is there for the task whose criterion has
// stopped being answerable at all.
func CloseRefusals(b Board, id string, recording []Result) []Refusal {
	var out []Refusal
	if !b.Declares(id) {
		out = append(out, Refusal{Op: OpClose, Kind: RefusalUnadded, Msg: fmt.Sprintf(
			"the board holds no task %s, so there is nothing to accept", id)})
	}
	// A close is made against work in progress, which is what keeps a draft
	// with no criteria from being closable by no results: there is nothing to
	// accept. It is the status and not a claimant on the state, as in
	// StartRefusals: the fold keeps the claimant of a task that has since
	// merged or been accepted (fold.go, State.Claimant).
	if status := b.Status(id); status != StatusInProgress {
		out = append(out, Refusal{Op: OpClose, Kind: RefusalUnclaimed, Msg: fmt.Sprintf(
			"%s is %s and nobody is working on it, so there is no work to accept", id, statusName(status))})
	}
	def, _ := b.Def(id)
	if len(def.Criteria) == 0 {
		out = append(out, Refusal{Op: OpClose, Kind: RefusalIncomplete, Msg: id +
			" carries no acceptance criteria, so there is nothing for the evidence to answer"})
	}
	out = append(out, dependencyRefusals(b, OpClose, id)...)
	for _, c := range def.Criteria {
		if answeredBy(recording, c.Name) {
			continue
		}
		if _, answered := b.Answer(id, c.Name); answered {
			continue
		}
		out = append(out, Refusal{Op: OpClose, Kind: RefusalUncovered, Subject: c.Name, Msg: fmt.Sprintf(
			"nothing answers the criterion %q of %s: %s", c.Name, id, normalized(c.Text))})
	}
	return out
}

// RecordRefusals is every reason a result may not be recorded against a task:
// whether there is work in progress to record it against. It is the acceptance
// gate's first question asked at the earlier moment, and it is the whole of the
// list.
//
// Nothing else record could ask belongs here. A dependency that is not done, a
// criterion nobody has written, an answer that contradicts yesterday's: none of
// them is a reason to hold back an answer somebody already has, which would
// make the honest act the awkward one and push the evidence back to close time,
// against trees that have since moved (Record). What the answers add up to is
// the acceptance gate's question and is asked once, there.
//
// The refusal is the verb's and not the acceptance gate's -- `record:unclaimed`
// beside `close:unclaimed` -- so that an override written to get a result
// recorded does not clear the acceptance too. Were it one refusal, a force past
// it would leave the acceptance gate finding its first question covered, and
// a task nobody ever claimed accepted on an override meant for something else:
// the reason RefusalIncomplete is raised and forced once per gate.
func RecordRefusals(b Board, id string) []Refusal {
	var out []Refusal
	// The status and not a claimant on the state, as in CloseRefusals: the
	// fold keeps the claimant of a task that has since merged or been accepted
	// (fold.go, State.Claimant).
	if status := b.Status(id); status != StatusInProgress {
		out = append(out, Refusal{Op: OpRecord, Kind: RefusalUnclaimed, Msg: fmt.Sprintf(
			"%s is %s and nobody is working on it, so there is no work to record a result against", id, statusName(status))})
	}
	return out
}

// dependencyRefusals is what a task waits for, as the named gate refuses it.
//
// Both gates ask the same question, which is the whole of what collapsing the
// dependency's gate dimension means: a dependency holds the start of a task
// and its acceptance alike, and a task that may not start may not be accepted
// either.
func dependencyRefusals(b Board, op Op, id string) []Refusal {
	var out []Refusal
	for _, on := range b.Unresolved(id) {
		if !b.Declares(on) {
			out = append(out, Refusal{Op: op, Kind: RefusalUndeclared, Subject: on, Msg: fmt.Sprintf(
				"%s depends on %s, which the board does not hold, so the edge names no task and can never open", id, on)})
			continue
		}
		out = append(out, Refusal{Op: op, Kind: RefusalBlocked, Subject: on, Msg: fmt.Sprintf(
			"%s waits on %s, which is %s", id, on, statusName(b.Status(on)))})
	}
	return out
}

// answeredBy reports whether the results of the act in hand answer a criterion.
func answeredBy(results []Result, criterion string) bool {
	return slices.ContainsFunc(results, func(r Result) bool { return r.Criterion == criterion })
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
// A refusal that an unlapsed force on the task already names is not a refusal
// here. That is what the escape hatch is for, and the override stays on the
// record either way: State.Forced is never cleared.
func Start(l *Log, d Folded, id, actor string) error {
	if err := named(id, actor); err != nil {
		return err
	}
	st := d.board.State(id)
	if standing := notOverridden(StartRefusals(d.board, id), st.ForcedOver); len(standing) > 0 {
		return refused(OpStart, id, standing)
	}
	def, _ := d.board.Def(id)
	// The pin is the obligations the start was made against, in the shape an
	// acceptance pins, so that the two are comparable and "the list that binds
	// is the one the implementer saw" has a mechanism behind it rather than
	// only a sentence.
	return l.AppendAt(d.tip, Event{
		Task: id, Kind: Started, Actor: actor,
		CriteriaPin: CriteriaPin(def.ID, def.Criteria),
	})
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
// letGo).
func Stop(l *Log, d Folded, id, actor, reason string) error {
	if err := named(id, actor); err != nil {
		return err
	}
	if strings.TrimSpace(reason) == "" {
		return errors.New("giving up a claim records why the task is going back in the queue, and no reason was given")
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
func Record(l *Log, d Folded, id, actor string, results []Result) error {
	if err := named(id, actor); err != nil {
		return err
	}
	e := Event{Task: id, Kind: Recorded, Actor: actor, Results: results}
	if err := d.board.Validate([]Event{e}); err != nil {
		return err
	}
	if err := resolving(l, id, results); err != nil {
		return err
	}
	st := d.board.State(id)
	if standing := notOverridden(RecordRefusals(d.board, id), st.ForcedOver); len(standing) > 0 {
		return refused(OpRecord, id, standing)
	}
	return l.AppendAt(d.tip, e)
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
func Close(l *Log, d Folded, id, actor string, results []Result) error {
	if err := named(id, actor); err != nil {
		return err
	}
	e := Event{Task: id, Kind: Closed, Actor: actor, Results: results}
	if err := d.board.Validate([]Event{e}); err != nil {
		return err
	}
	// Before the gate, because this is the call being malformed and the gate's
	// answer is the board's: a close carrying a tree the repository does not
	// hold must not be reported as a refusal somebody could force past
	// (resolving).
	if err := resolving(l, id, results); err != nil {
		return err
	}
	st := d.board.State(id)
	if standing := notOverridden(CloseRefusals(d.board, id, results), st.ForcedOver); len(standing) > 0 {
		return refused(OpClose, id, standing)
	}
	def, _ := d.board.Def(id)
	e.CriteriaPin = CriteriaPin(def.ID, def.Criteria)
	return l.AppendAt(d.tip, e)
}

// Retraction is what one retraction reports.
//
// It is data a caller walks and not a sentence it parses: the reconciliation
// check reports a finding per dependent, so this is a seam between the two
// rather than output for a terminal.
//
// What the withdrawal did to the task's status is deliberately not in it. The
// fold owns the one level of undo a judgment can be withdrawn through and does
// not expose the status it restores, so the new status is read by folding the
// log again -- as it is after every other verb -- and this type cannot
// disagree with the fold about it.
type Retraction struct {
	// Task is the task whose judgment was withdrawn.
	Task string

	// Dependents is every task waiting on this one whose own work had already
	// started, as the read the retraction was decided against saw them. It is
	// empty in the ordinary case, where nothing had.
	Dependents []Dependent
}

// Dependent is one task that waits on a retraction's subject and had already
// started.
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
	case statusUnadded, StatusDraft, StatusBlocked, StatusReady:
		return false
	default:
		return false
	}
}

// Retract withdraws a task's acceptance.
//
// The fold returns the task to the status it held before the judgment -- in
// the ordinary case the claim it was accepted from, which stands, so the
// claimant can put the work right and close again.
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
// with a person.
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
	return Retraction{Task: id, Dependents: StartedDependents(d.board, id)}, nil
}

// Force records an override of one refusal a gate raised. It is the design's
// escape hatch, and the point of it is not to make the gate unbreakable but to
// make breaking it leave a mark: a gate with no hatch gets routed around
// outside the tool, where nothing records it at all.
//
// It records the override and does not act on it. The start or close that
// follows is an ordinary one, which finds the refusal covered; keeping the two
// apart is what makes the exception a line in the log rather than a flag on a
// command.
//
// The refusal named must be one the gate raised in this call, and the refusal
// the gate raised carries its subject -- which dependency, which claimant,
// which criterion -- so an override is as narrow as the reason for it.
func Force(l *Log, d Folded, op Op, id, actor, reason, overrides string) error {
	if err := named(id, actor); err != nil {
		return err
	}
	if strings.TrimSpace(reason) == "" {
		return errors.New("a force records why the gate was overridden, and no reason was given")
	}
	if strings.TrimSpace(overrides) == "" {
		return errors.New("a force names the refusal it overrides, and no refusal was named")
	}
	raised, err := opRefusals(op, d.board, id)
	if err != nil {
		return err
	}
	if !raises(raised, overrides) {
		return fmt.Errorf("%w: a force names a refusal the gate raised, and %s did not raise %s for %s: it raised %s",
			ErrRefused, refusing(op), Shown(overrides), Safe(id), raisedNames(raised))
	}
	return l.AppendAt(d.tip, Event{Task: id, Kind: Forced, Actor: actor, Reason: reason, Overrides: overrides})
}

// opRefusals is one named operation's refusals, for the caller that asks about
// an operation rather than implements one: Force, which checks that the refusal
// it is asked to override is one that operation raised.
//
// An operation this binary does not have is a usage error and not a refusal. A
// force naming one is a command nobody could have meant, and answering it with
// ErrRefused would put a typo on the footing the exit-code contract keeps for
// an unmet gate.
func opRefusals(op Op, b Board, id string) ([]Refusal, error) {
	switch op {
	case OpStart:
		return StartRefusals(b, id), nil
	case OpRecord:
		return RecordRefusals(b, id), nil
	case OpClose:
		return CloseRefusals(b, id, nil), nil
	default:
		return nil, fmt.Errorf("a force names the verb whose refusal it overrides, and %q raises none", op)
	}
}

// Unlapsed lists the overrides recorded on a task that still stand: the
// refusals a Forced event named that would be raised again now. The rest have
// lapsed and are not reported.
//
// Every operation is asked. An override names one operation's refusal and the
// names cannot be mistaken for one another, so asking the start gate alone
// would report every close override as lapsed from the moment it was written
// -- which is the one way an override can disappear without the refusal it
// covers having stopped holding, and the same would go for a record's the day
// an operation was left out of this list.
//
// Lapsing is what keeps the hatch from becoming the route. An override is
// recorded against the refusal it names, so a force past "V21 holds this" stops
// being reported the moment V21 is accepted, and the reconciliation check --
// which reports an unlapsed force -- goes quiet with nobody having to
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
	raised := slices.Concat(StartRefusals(b, id), RecordRefusals(b, id), CloseRefusals(b, id, nil))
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

// notOverridden drops the refusals an override already names. An override
// covers the refusal it names and no other, which is what makes a refusal name
// carrying its subject worth having: forcing past one dependency leaves the
// next one holding the task.
func notOverridden(refusals []Refusal, over []string) []Refusal {
	if len(over) == 0 {
		return refusals
	}
	standing := make([]Refusal, 0, len(refusals))
	for _, r := range refusals {
		if !slices.Contains(over, r.Name()) {
			standing = append(standing, r)
		}
	}
	return standing
}

// raises reports whether one of the refusals goes by name.
func raises(refusals []Refusal, name string) bool {
	return slices.ContainsFunc(refusals, func(r Refusal) bool { return r.Name() == name })
}

// refused is the error a gate answers with when it will not act: every reason,
// each carrying the name a force would have to quote.
func refused(op Op, id string, refusals []Refusal) error {
	lines := make([]string, 0, len(refusals))
	for _, r := range refusals {
		lines = append(lines, r.String())
	}
	return fmt.Errorf("%w: %s refuses %s: %s", ErrRefused, refusing(op), Safe(id), strings.Join(lines, "; "))
}

// refusing names what said no, as a sentence somebody reads names it -- which
// is not the Op's own token.
//
// The token is the verb, because the verb is what a user types and quotes back
// to a force; the two gates go by the names the design gives them, "the start
// gate" and "the acceptance gate", which is what the brief has always called
// them (cli/brief.go, writeExceptions) and what a reader looking either up will
// find. A `close:` refusal reported as "the close gate" was the one name in
// this program that appeared nowhere else.
//
// Record is named for the verb and not for a gate, because the question it
// raises is the acceptance gate's own, asked at the earlier moment
// (RecordRefusals), and a third gate is not what this program has.
func refusing(op Op) string {
	switch op {
	case OpStart:
		return "the start gate"
	case OpClose:
		return "the acceptance gate"
	case OpRecord:
		return string(OpRecord)
	default:
		return string(op)
	}
}

// raisedNames says what the gate did raise, so that a force naming the wrong
// refusal is one copy away from naming a right one.
func raisedNames(refusals []Refusal) string {
	if len(refusals) == 0 {
		return "nothing at all"
	}
	names := make([]string, 0, len(refusals))
	for _, r := range refusals {
		names = append(names, r.Name())
	}
	return strings.Join(names, ", ")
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
