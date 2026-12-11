package task

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The gates are bookkeeping and not a security boundary, and the design says
// so outright. Eight rounds of adversarial review tried to make a false
// "done" cost more than doing the work and failed: the closer supplies its
// own evidence, types its own actor, and the tool never runs the command it
// records. So the design stopped claiming to prevent fabrication and settled
// for a record that is complete and attributable. What a gate here refuses is
// an honest mistake -- starting a task whose prerequisites nobody read, or
// whose obligations nobody wrote down -- and nothing in it depends on two
// actors differing, because every agent and the owner of the first consumer
// share one credential (event.go, Event.Actor).
//
// Every refusal has a name, and that name is the whole mechanism behind the
// escape hatch: a force names the refusal it overrides, the gate checks that
// the refusal is one it actually raised in that call, and the override lapses
// on its own once the gate stops raising it. A force over a refusal that
// never held could never stop holding either, which would be an override
// nothing could ever expire -- and an override that never expires becomes the
// standard route past a dead agent's claim and every merged edge, which all
// three reviewers of 2026-12-08 reached independently.

// ErrRefused reports a gate that would not act. It is the exit-code
// contract's refusal, as against a usage error, so a caller can tell the two
// apart without reading the message.
var ErrRefused = errors.New("the gate refused")

// RefusalKind is what a gate refused on.
//
// Each value is written into a Forced event's Overrides field and compared
// for equality when an override is tested for lapsing, so it is frozen:
// renaming one would orphan every force in the log that quoted it.
type RefusalKind string

const (
	// RefusalIncomplete reports a task whose blocker list pitmaster did not
	// read in full. An unread edge means the gate cannot know what the task
	// waits for, so the design fails safe towards blocked (graph.go,
	// Graph.Incomplete).
	RefusalIncomplete RefusalKind = "incomplete"

	// RefusalCriteria reports a task whose definition says nothing about
	// what finishing it means, a task no definition declares included:
	// obligations come from the definition, and a task nobody has said "done
	// means this" about cannot be started.
	RefusalCriteria RefusalKind = "criteria"

	// RefusalBlocked reports one unresolved prerequisite, and there is one
	// refusal per prerequisite. Naming it is what keeps a force past one
	// prerequisite from quietly covering the next.
	RefusalBlocked RefusalKind = "blocked"

	// RefusalClaimed reports a claim that stands, naming the claimant for
	// the same reason: an override of one agent's stale claim is not an
	// override of the next agent's live one.
	RefusalClaimed RefusalKind = "claimed"
)

// Refusal is one reason a gate said no.
type Refusal struct {
	// Op is the operation refused, so that the close gate's refusals and the
	// claim gate's cannot be mistaken for one another in an Overrides field.
	Op GateOp

	Kind RefusalKind

	// Subject is what makes a refusal specific where its kind alone does
	// not: the prerequisite holding the task, the actor whose claim stands.
	// It is empty where the refusal is about the task itself.
	Subject string

	// Msg is the sentence somebody reads. Nothing compares it.
	Msg string
}

// refusalSep separates the parts of a refusal's name.
const refusalSep = ":"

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

// String is the refusal as a line of output: the sentence first, then the
// name a force would have to quote, so overriding one is a copy rather than a
// guess.
func (r Refusal) String() string { return fmt.Sprintf("%s (%s)", r.Msg, r.Name()) }

// Folded is the log as one read saw it: the tip the read was taken at, and
// the state its events folded to.
//
// The two travel together because a gate decides against the state and
// appends at the tip. A decision folded from one read but appended at
// whatever the branch holds now is exactly the race the compare-and-swap
// exists to catch (log.go, (*Log).AppendAt), so the fields are unexported: a
// caller able to set a tip beside states it did not come from could hand a
// gate a decision about a log that no longer exists.
type Folded struct {
	tip    string
	states map[string]State
}

// FoldLog reads the log and folds it into the state every gate decides
// against.
//
// A log that is not whole is an error here and no gate runs. Read answers
// with the events it could read beside the refusals, which is right for a
// report and wrong for a decision: a task could read unclaimed because the
// claim is the one line that would not decode.
func FoldLog(l *Log) (Folded, error) {
	events, err := l.Read()
	if err != nil {
		return Folded{}, err
	}
	return Folded{tip: l.Tip(), states: Fold(events)}, nil
}

// Tip is the commit the read was taken at, and so the tip a gate's append is
// made against.
func (f Folded) Tip() string { return f.tip }

// States is what the log said about every task it holds events for.
func (f Folded) States() map[string]State { return f.states }

// ClaimRefusals is every reason the claim gate refuses to start a task, given
// the definitions, the graph, and the state the log folded to. An empty list
// is a claim the gate allows.
//
// It is exported because it is the whole of the gate's judgment and three
// callers need it: Claim, which refuses on it; Force, which checks that the
// refusal it is asked to override is one of these; and Unlapsed, which is how
// an override expires.
//
// Every reason is listed rather than the first. A force overrides one refusal
// at a time, so an implementer meeting three of them needs all three in front
// of it rather than one per round trip. The order is Graph.Refine's -- what
// pitmaster could not read, then what nobody wrote down, then what the task
// waits for, then who holds it -- which runs from the reasons a reader can do
// nothing about to the ones they can.
func ClaimRefusals(g Graph, defs map[string]Def, st map[string]State, id string) []Refusal {
	var out []Refusal
	if g.Incomplete(id) {
		out = append(out, Refusal{Op: OpClaim, Kind: RefusalIncomplete, Msg: fmt.Sprintf(
			"pitmaster did not read the whole of what %s declares, so it cannot say what the task waits for", id)})
	}
	switch def, declared := defs[id]; {
	case !declared:
		out = append(out, Refusal{Op: OpClaim, Kind: RefusalCriteria, Msg: fmt.Sprintf(
			"no definition pitmaster read declares %s, so nothing says what finishing it would mean", id)})
	case len(def.Criteria) == 0:
		out = append(out, Refusal{Op: OpClaim, Kind: RefusalCriteria, Msg: fmt.Sprintf(
			"the definition of %s carries no acceptance criteria, so nobody has written down what finishing it means", id)})
	}
	for _, on := range g.Unresolved(id, OpClaim, st) {
		out = append(out, Refusal{Op: OpClaim, Kind: RefusalBlocked, Subject: on, Msg: fmt.Sprintf(
			"%s waits on %s, which has not reached the release its declaration names", id, on)})
	}
	// A live claim is what StatusInProgress means, and it is the predicate
	// rather than a claimant on the state: the fold keeps the claimant of a
	// task that has since merged, and claiming a merged task is the
	// acceptance path for every ship the migration backfills (fold.go, the
	// {StatusShipped, Claimed} rule).
	if st[id].Status == StatusInProgress {
		out = append(out, Refusal{Op: OpClaim, Kind: RefusalClaimed, Subject: st[id].Claimant, Msg: fmt.Sprintf(
			"%s is already claimed by %s", id, claimantName(st[id].Claimant))})
	}
	return out
}

// Claim records that actor has started a task, refusing wherever the claim
// gate does.
//
// The gate is evaluated against the state d folded, and the append is made at
// the tip d was read at. That is what makes git's compare-and-swap the mutual
// exclusion between the agents rather than a patch over it: of two claims
// decided from one read exactly one lands, and the other is ErrLostRace with
// nothing written. The answer to losing is to read the log and decide again,
// never to retry the write (log.go, ErrLostRace).
//
// A refusal that an unlapsed force on the task already names is not a refusal
// here. That is what the escape hatch is for, and the override stays on the
// record either way: State.Forced is never cleared.
func Claim(l *Log, d Folded, g Graph, defs map[string]Def, id, actor string) error {
	if err := named(id, actor); err != nil {
		return err
	}
	if standing := notOverridden(ClaimRefusals(g, defs, d.states, id), d.states[id].ForcedOver); len(standing) > 0 {
		return refused(OpClaim, id, standing)
	}
	e := Event{Task: id, Kind: Claimed, Actor: actor}
	// The hash pins the definition the claim was made against, which is what
	// a close is later checked against (def.go, Def.Hash). A task no
	// definition declares is claimable only over a force, and hashing the
	// zero Def would record that judgment as though a definition had been
	// read.
	if def, declared := defs[id]; declared {
		e.DefHash = def.Hash()
	}
	return l.AppendAt(d.tip, e)
}

// Unclaim gives up the claim on a task, which is the `release` verb: the task
// goes back to unclaimed, and the same agent re-dispatched or another one can
// claim it again. The function is not called Release because that word is
// already the release condition a blocker waits for (def.go, Release), and
// the two have nothing to do with one another.
//
// It writes a Retracted event and not a Released one. Released records a
// blocker opening and says nothing about the claim on the task it names
// (owner, 2026-12-10); Retracted withdraws the task's last advancing
// judgment, whichever it was, and on a claimed task that judgment is the
// claim (controller, 2026-12-11). An implementer dying mid-task is routine
// here, so this path works with no force at all: a force for the ordinary
// case is how the override becomes standard procedure in week one.
//
// Only a claimed task has a claim to give up. A Retracted event met by an
// accepted task withdraws its acceptance, which is a different act with its
// own verb, so a release that met one would quietly un-accept the task.
func Unclaim(l *Log, d Folded, id, actor, reason string) error {
	if err := named(id, actor); err != nil {
		return err
	}
	if strings.TrimSpace(reason) == "" {
		return errors.New("giving up a claim records why the task is going back in the queue, and no reason was given")
	}
	if status := d.states[id].Status; status != StatusInProgress {
		return fmt.Errorf("%w: %s is %s and holds no claim to give up", ErrRefused, id, statusName(status))
	}
	return l.AppendAt(d.tip, Event{Task: id, Kind: Retracted, Actor: actor, Reason: reason})
}

// Force records an override of one refusal the claim gate raised. It is the
// design's escape hatch, and the point of it is not to make the gate
// unbreakable but to make breaking it leave a mark: a gate with no hatch gets
// routed around outside the tool, where nothing records it at all.
//
// It records the override and does not act on it. The claim that follows is an
// ordinary Claim, which finds the refusal covered; keeping the two apart is
// what makes the exception a line in the log rather than a flag on a command.
//
// The refusal named must be one the gate raised in this call, and the refusal
// the gate raised carries its subject -- which prerequisite, which claimant --
// so an override is as narrow as the reason for it.
func Force(l *Log, d Folded, g Graph, defs map[string]Def, id, actor, reason, overrides string) error {
	if err := named(id, actor); err != nil {
		return err
	}
	if strings.TrimSpace(reason) == "" {
		return errors.New("a force records why the gate was overridden, and no reason was given")
	}
	if strings.TrimSpace(overrides) == "" {
		return errors.New("a force names the refusal it overrides, and no refusal was named")
	}
	raised := ClaimRefusals(g, defs, d.states, id)
	if !raises(raised, overrides) {
		return fmt.Errorf("%w: a force names a refusal the gate raised, and the claim gate did not raise %q for %s: it raised %s",
			ErrRefused, overrides, id, raisedNames(raised))
	}
	return l.AppendAt(d.tip, Event{Task: id, Kind: Forced, Actor: actor, Reason: reason, Overrides: overrides})
}

// Unlapsed lists the overrides recorded on a task that still stand: the
// refusals a Forced event named that the claim gate would raise again now.
// The rest have lapsed and are not reported.
//
// Lapsing is what keeps the hatch from becoming the route. An override is
// recorded against the refusal it names, so a force past "V21 holds this"
// stops being reported the moment V21 reaches the release its declaration
// asks for, and the reconciliation check -- which reports an unlapsed force --
// goes quiet with nobody having to acknowledge anything.
//
// That a task's state once rested on an override does not lapse with it:
// State.Forced is never cleared, because an exception that disappears on the
// next ordinary event is an exception nobody can audit.
func Unlapsed(g Graph, defs map[string]Def, st map[string]State, id string) []string {
	over := st[id].ForcedOver
	if len(over) == 0 {
		return nil
	}
	raised := ClaimRefusals(g, defs, st, id)
	var standing []string
	for _, name := range over {
		if raises(raised, name) {
			standing = append(standing, name)
		}
	}
	return standing
}

// named refuses a call that does not say which task it is about or who is
// acting. Both are usage errors rather than refusals: a gate cannot judge a
// task it was not given, and an event with no Actor records a transition
// nobody is attributable for, which is the whole of what Actor is for.
func named(id, actor string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("a gate decides about one task, and no task was given")
	}
	if strings.TrimSpace(actor) == "" {
		return errors.New("every event records who acted, and no actor was given")
	}
	return nil
}

// notOverridden drops the refusals an override already names. An override
// covers the refusal it names and no other, which is what makes a refusal
// name carrying its subject worth having: forcing past one prerequisite
// leaves the next one holding the task.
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

// refused is the error a gate answers with when it will not act: every
// reason, each carrying the name a force would have to quote.
func refused(op GateOp, id string, refusals []Refusal) error {
	lines := make([]string, 0, len(refusals))
	for _, r := range refusals {
		lines = append(lines, r.String())
	}
	return fmt.Errorf("%w: the %s gate refuses %s: %s", ErrRefused, op, id, strings.Join(lines, "; "))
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
// Actor is one no verb of this package writes, and a sentence ending in
// "claimed by " would read as a defect in the message rather than in the log.
func claimantName(actor string) string {
	if actor == "" {
		return "an actor the claim did not record"
	}
	return actor
}

// statusName renders a status for a message, the zero one included: that one
// is a fact about the log rather than a state a task reaches (fold.go,
// Status).
func statusName(s Status) string {
	if s == statusUnregistered {
		return "a task the log has never registered"
	}
	return string(s)
}
