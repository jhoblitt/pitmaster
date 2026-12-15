package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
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
	// means this" about can neither be started nor be accepted.
	//
	// Both gates raise it, and each has to be forced separately. A task
	// claimed over a forced claim:criteria was closable with no results at
	// all, because with no criteria there is nothing for the evidence rules to
	// check: one force at claim time reached past the whole close gate. The
	// honest claim this design settled on is that every bypass is named and
	// recorded, and a bypass an unrelated force opens in silence is the shape
	// those rounds rejected (owner, 2026-12-11).
	RefusalCriteria RefusalKind = "criteria"

	// RefusalBlocked reports one unresolved prerequisite, and there is one
	// refusal per prerequisite. Naming it is what keeps a force past one
	// prerequisite from quietly covering the next.
	RefusalBlocked RefusalKind = "blocked"

	// RefusalUndeclared reports a prerequisite no definition declares, naming
	// it. It is a kind of its own rather than a blocked prerequisite because
	// the two call for different work: a blocked one is waited for, and this
	// one is a line to correct -- a declaration naming an id nothing declares
	// is an error, and a dependency must name a task that is defined (owner,
	// 2026-12-14).
	//
	// Such an edge never opens. released answers false for a prerequisite the
	// graph has no node for, whatever the log says about that id, so a task
	// behind one is blocked for ever; reporting it as `blocked:BC-99` sent its
	// reader to look up the progress of a task that does not exist. This
	// refusal says the id is undeclared, which is almost always a typo for one
	// that is.
	//
	// It is forceable like every other refusal, and it lapses the way every
	// other one does: once a definition declares the id, this is not raised
	// again and the override stops being reported (see Unlapsed). The hatch is
	// the owner's requirement -- no dangling edge without some sort of force
	// flag -- and a force is the one pitmaster has.
	RefusalUndeclared RefusalKind = "undeclared"

	// RefusalClaimed reports a claim that stands, naming the claimant for
	// the same reason: an override of one agent's stale claim is not an
	// override of the next agent's live one.
	RefusalClaimed RefusalKind = "claimed"

	// RefusalUnregistered reports a claim on a task the log has never
	// registered. Claiming presupposes registering: the fold reports no
	// status for such a task and invents none, so a claim that landed on one
	// would be state that exists and is never reported -- the silent loss
	// this design refuses everywhere else (owner, 2026-12-11).
	RefusalUnregistered RefusalKind = "unregistered"

	// RefusalUnclaimed reports a close on a task that holds no live claim.
	// It is the close gate's first question and the design's third review
	// focus: without it a draft with no criteria is closable by no results,
	// which routes around the criteria gate and every blocker at once.
	//
	// It is not the whole of that answer. A task claimed over a forced
	// claim:criteria does hold a live claim, so this refusal passes it and the
	// evidence rules have no criteria to judge it by; what answers that one is
	// the close gate's own RefusalCriteria.
	RefusalUnclaimed RefusalKind = "unclaimed"

	// RefusalCloser reports a close by neither the claimant nor the
	// controller, naming the closer. The sanctioned handoff has the
	// implementer claim and the controller close, so the gate accepts that
	// pair; nothing here depends on the two differing.
	RefusalCloser RefusalKind = "closer"

	// RefusalUncovered reports a criterion no result covers.
	RefusalUncovered RefusalKind = "uncovered"

	// RefusalRepeated reports a criterion more than one result covers. It is
	// a kind of its own rather than part of a count check, because a count
	// of results against a count of criteria passes two results for the
	// first criterion and none for the second -- which is exactly the
	// mistake a hurried close makes.
	RefusalRepeated RefusalKind = "repeated"

	// RefusalStray reports a result naming a position the criteria list does
	// not have. Passing over it would keep evidence nothing reads, recorded
	// against a criterion that does not exist.
	RefusalStray RefusalKind = "stray"

	// RefusalFailed reports a recorded result whose command exited non-zero.
	RefusalFailed RefusalKind = "failed"

	// RefusalUnattested reports a criterion no command settles whose result
	// attests nothing. What the tool records for such a criterion is what
	// the closer says it checked, and an empty attestation says nothing a
	// later reader could find false.
	RefusalUnattested RefusalKind = "unattested"

	// RefusalNoTree reports a result naming a command and no tree. Evidence
	// naming no tree is unfalsifiable, and the tree is provenance a reader
	// uses rather than anything a gate verifies (event.go, Result.Tree).
	RefusalNoTree RefusalKind = "notree"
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
// of it rather than one per round trip. Registration comes first, being the
// precondition of every other question; after it the order is Graph.Refine's
// -- what pitmaster could not read, then what nobody wrote down, then what
// the task waits for, then who holds it -- which runs from the reasons a
// reader can do nothing about to the ones they can.
func ClaimRefusals(g Graph, defs map[string]Def, st map[string]State, id string) []Refusal {
	var out []Refusal
	if st[id].Status == statusUnregistered {
		out = append(out, Refusal{Op: OpClaim, Kind: RefusalUnregistered, Msg: fmt.Sprintf(
			"the log has never registered %s, so there is no task on the board to start", id)})
	}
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
		if !g.Declares(on) {
			out = append(out, Refusal{Op: OpClaim, Kind: RefusalUndeclared, Subject: on, Msg: fmt.Sprintf(
				"%s declares a prerequisite on %s, which no definition declares, so the edge names no task and can never open", id, on)})
			continue
		}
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
	// The pin is the obligations the claim was made against, in the shape a
	// close pins, so that the two are comparable and "the list that binds is
	// the one the claim saw" has a mechanism behind it rather than only a
	// sentence (owner, 2026-12-11).
	//
	// It is not Def.Hash, which also covers the blockers. Comparing two
	// judgments through that one would report a difference whenever a
	// dependency line was rewritten, which says nothing about what the task
	// had to satisfy: the noisy report this design rejects (see CriteriaPin).
	//
	// A task no definition declares pins nothing, as in Close: the pin of an
	// empty list would record the judgment as though a definition had been
	// read and found to ask for nothing. Claiming one takes a force.
	if def, declared := defs[id]; declared {
		e.DefHash = CriteriaPin(id, def.Criteria)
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

// CloseRefusals is every reason the close gate refuses to accept a task that
// the board alone decides: whether there is a claim to close against, whether
// anybody wrote down what accepting it would mean, and what the acceptance
// waits for. An empty list is not a close the gate allows, because the
// evidence is the other half of the question and Close judges that against
// the criteria.
//
// It is kept apart from the evidence for one reason: these are the refusals a
// force can name. A force is written before the close it clears the way for,
// so it carries no results, and a refusal about the evidence in hand is one
// no gate could have raised in that call -- which is the check Force makes.
//
// The criteria refusal is here rather than with the evidence because it is a
// fact about the board: whether there are obligations at all. That also makes
// it forceable, which it has to be, since a task whose plan heading was
// renamed mid-way would otherwise be unclosable for ever -- and a gate with no
// hatch is routed around outside the tool, where nothing records it. What the
// hatch costs is a second override, named and recorded, which goes on being
// reported for as long as the criteria are missing (see Unlapsed).
//
// The order is the claim gate's: what pitmaster could not read, then what the
// board does not hold, then what nobody wrote down, then what the task waits
// for.
func CloseRefusals(g Graph, defs map[string]Def, st map[string]State, id string) []Refusal {
	var out []Refusal
	// A flagged or unparsed declaration yields no blockers at all, so an
	// unread declaration reads as "nothing holds the close". The claim gate
	// fails safe towards blocked for that reason and the close gate cannot
	// afford to do otherwise: the alternative is accepting a task whose
	// acceptance an edge nobody read was holding (graph.go, Graph.Unresolved).
	if g.Incomplete(id) {
		out = append(out, Refusal{Op: OpClose, Kind: RefusalIncomplete, Msg: fmt.Sprintf(
			"pitmaster did not read the whole of what %s declares, so it cannot say what holds the acceptance", id)})
	}
	// A close is made against a claim, which is what keeps a draft with no
	// criteria from being closable by no results: there is nothing to close.
	// It is the status and not a claimant on the state, as in ClaimRefusals:
	// the fold keeps the claimant of a task that has since merged or been
	// accepted (fold.go, State.Claimant).
	if st[id].Status != StatusInProgress {
		out = append(out, Refusal{Op: OpClose, Kind: RefusalUnclaimed, Msg: fmt.Sprintf(
			"%s is %s and holds no claim to close against", id, statusName(st[id].Status))})
	}
	// The list that binds is the definition's, so an empty one is an
	// acceptance against no obligations at all. Both emptinesses answer to one
	// refusal, as in ClaimRefusals, so that one force covers whichever shape
	// the task is in.
	switch def, declared := defs[id]; {
	case !declared:
		out = append(out, Refusal{Op: OpClose, Kind: RefusalCriteria, Msg: fmt.Sprintf(
			"no definition pitmaster read declares %s, so nothing says what accepting it would mean", id)})
	case len(def.Criteria) == 0:
		out = append(out, Refusal{Op: OpClose, Kind: RefusalCriteria, Msg: fmt.Sprintf(
			"the definition of %s carries no acceptance criteria, so there is nothing for the evidence to answer", id)})
	}
	for _, on := range g.Unresolved(id, OpClose, st) {
		if !g.Declares(on) {
			out = append(out, Refusal{Op: OpClose, Kind: RefusalUndeclared, Subject: on, Msg: fmt.Sprintf(
				"%s declares a prerequisite on %s, which no definition declares, so the edge names no task and can never open", id, on)})
			continue
		}
		out = append(out, Refusal{Op: OpClose, Kind: RefusalBlocked, Subject: on, Msg: fmt.Sprintf(
			"%s cannot be accepted while %s has not reached the release its declaration names", id, on)})
	}
	return out
}

// Closing is what one close says about itself: who is recording it, who else
// the handoff sanctions, the criteria list the closer read, and the evidence.
//
// The results are recorded and not produced. The tool does not run the
// commands: a multi-minute build would queue behind one host-wide lock and
// would run against a main another change may have broken, so a close
// supplies the result of a run that already happened (design, "Acceptance
// criteria, and what checked means").
type Closing struct {
	// Closer is the actor recording the acceptance, and the Actor of the
	// event. Nothing here depends on it differing from the claimant: every
	// agent and the owner share one credential (event.go, Event.Actor).
	Closer string

	// Controller is the one other actor the gate accepts, and empty where a
	// repository names none -- then only the claimant may close. The
	// implementer claims and the controller ships and closes, so a gate that
	// refused every closer but the claimant would make the only sanctioned
	// handoff illegal.
	Controller string

	// Criteria is the list the closer read, where it recorded one. It is
	// reported against the list that binds and never adjudicated.
	Criteria []Criterion

	// Results is the evidence: one result per criterion of the list that
	// binds, each answering the criterion at its own position.
	Results []Result
}

// Close records a task accepted against its criteria, refusing wherever the
// close gate does.
//
// The list that binds is the definition's. Criteria live in the tracked
// repository and change through a reviewed pull request, which is the whole
// of the owner's requirement that changing them cost a review; a close judged
// against a list the closer brought with it would be a close against
// obligations nobody reviewed. Where the two differ the difference is
// recorded on the event and the close is NOT refused: carrying criteria into
// the definition file in the task's own pull request is exactly what the
// design asks for, so refusing a close for it would refuse the design
// (design, "Criteria that land in the work's own pull request change their
// own hash"). Which of the two texts is the better statement of the
// obligation is not a question any program can answer, and nothing here
// tries: see CriteriaDrift.
//
// The event pins the criteria content and not the whole definition, for the
// same reason. A definition hash moves when a dependency line is rewritten,
// and that says nothing about what the task had to satisfy.
//
// As in Claim, the gate is evaluated against the state d folded and the
// append is made at the tip d was read at, so of two closes decided from one
// read exactly one lands and the other is ErrLostRace with nothing written.
func Close(l *Log, d Folded, g Graph, defs map[string]Def, id string, c Closing) error {
	if err := named(id, c.Closer); err != nil {
		return err
	}
	def, declared := defs[id]
	st := d.states[id]
	standing := notOverridden(slices.Concat(
		CloseRefusals(g, defs, d.states, id),
		closingRefusals(id, def.Criteria, st.Claimant, c),
	), st.ForcedOver)
	if len(standing) > 0 {
		return refused(OpClose, id, standing)
	}
	e := Event{
		Task: id, Kind: Done, Actor: c.Closer, Evidence: c.Results,
		Reason: driftReason(id, CriteriaDrift(def.Criteria, c.Criteria)),
	}
	// A task no definition declares pins nothing, for Claim's reason: the
	// pin of an empty list would record the judgment as though a definition
	// had been read and found to ask for nothing.
	if declared {
		e.DefHash = CriteriaPin(id, def.Criteria)
	}
	return l.AppendAt(d.tip, e)
}

// closingRefusals is every reason the gate refuses the close in hand rather
// than the board: who is closing, and whether the evidence answers the
// criteria that bind.
//
// Each criterion is answered exactly once. A count of results against a count
// of criteria passes two results for the first criterion and none for the
// second, so coverage is counted per criterion and both shapes are named.
//
// These refusals are not ones a force can name, because a force carries no
// evidence and so cannot raise them (see Force). That is the narrower hatch
// on purpose: the way past a criterion that did not pass is a result that
// says what did happen, which the log keeps and a reader can weigh, rather
// than an override that records only that somebody went ahead.
//
// A name is reported once. Two results for one criterion that both exited
// non-zero are one repeated criterion and one failure, not a list that says
// the same thing twice.
func closingRefusals(id string, criteria []Criterion, claimant string, c Closing) []Refusal {
	var out []Refusal
	seen := make(map[string]struct{}, len(c.Results))
	add := func(kind RefusalKind, subject, msg string) {
		r := Refusal{Op: OpClose, Kind: kind, Subject: subject, Msg: msg}
		if _, held := seen[r.Name()]; held {
			return
		}
		seen[r.Name()] = struct{}{}
		out = append(out, r)
	}

	// A task nobody holds has no claimant to compare the closer with, and
	// CloseRefusals has already refused it; naming an unsanctioned closer
	// for a task nobody claimed would read as a second, different fault.
	if claimant != "" && c.Closer != claimant && (c.Controller == "" || c.Closer != c.Controller) {
		add(RefusalCloser, c.Closer, fmt.Sprintf(
			"%s is claimed by %s, and %s is neither the claimant nor the controller",
			id, claimantName(claimant), c.Closer))
	}

	covering := make(map[int]int, len(c.Results))
	for _, r := range c.Results {
		covering[r.Criterion]++
	}
	for i := range criteria {
		switch n := covering[i]; {
		case n == 0:
			add(RefusalUncovered, strconv.Itoa(i), fmt.Sprintf(
				"no result covers criterion %d of %s: %s", i, id, normalized(criteria[i].Text)))
		case n > 1:
			add(RefusalRepeated, strconv.Itoa(i), fmt.Sprintf(
				"%d results cover criterion %d of %s, and a criterion is answered once", n, i, id))
		}
	}

	for _, r := range c.Results {
		if r.Criterion < 0 || r.Criterion >= len(criteria) {
			add(RefusalStray, strconv.Itoa(r.Criterion), fmt.Sprintf(
				"a result covers criterion %d, and %s carries %d", r.Criterion, id, len(criteria)))
			continue
		}
		if r.ExitCode != 0 {
			add(RefusalFailed, strconv.Itoa(r.Criterion), fmt.Sprintf(
				"the result for criterion %d of %s records exit code %d", r.Criterion, id, r.ExitCode))
		}
		if len(r.Command) > 0 && strings.TrimSpace(r.Tree) == "" {
			add(RefusalNoTree, strconv.Itoa(r.Criterion), fmt.Sprintf(
				"the result for criterion %d of %s names a command and no tree it ran against", r.Criterion, id))
		}
		if len(criteria[r.Criterion].Command) == 0 && strings.TrimSpace(r.Attested) == "" {
			add(RefusalUnattested, strconv.Itoa(r.Criterion), fmt.Sprintf(
				"criterion %d of %s is settled by an attestation, and its result attests nothing", r.Criterion, id))
		}
	}
	return out
}

// criteriaDomain separates this hash from the event id's and the whole
// definition's: see Event.ID.
const criteriaDomain = "pitmaster.criteria"

// CriteriaPin pins the obligations a judgment was made against: a task's id
// and its acceptance criteria, and nothing else.
//
// It is not Def.Hash, which covers the task's blockers too. A judgment pinned
// to that one is unpinned by a rewritten dependency line, and a rewritten
// dependency line says nothing about what the task had to satisfy. The id is
// in for Def.Hash's reason: two tasks with identical criteria must not share
// a pin and let a mix-up between them pass unseen.
//
// Whitespace inside a criterion's text is normalized away, because reflowing
// a line is not a change to the obligation; a command's arguments are pinned
// exactly, because whitespace inside an argument is part of the argument
// (def.go, Def.Hash).
func CriteriaPin(id string, criteria []Criterion) string {
	buf := make([]byte, 0, 256)
	buf = appendFramed(buf, criteriaDomain)
	buf = appendFramed(buf, id)
	buf = appendFramed(buf, strconv.Itoa(len(criteria)))
	for _, c := range criteria {
		buf = appendFramed(buf, normalized(c.Text))
		buf = appendFramed(buf, strconv.Itoa(len(c.Command)))
		for _, arg := range c.Command {
			buf = appendFramed(buf, arg)
		}
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:])
}

// CriteriaChange is one position at which the criteria a close read differ
// from the ones that bind. Both texts are carried as written, because the
// whole of what this is for is a person reading them side by side.
type CriteriaChange struct {
	// Criterion is the position in both lists.
	Criterion int

	// Binding is the obligation the definition carries at that position and
	// Closing the one the closer read there. Either is empty where its list
	// is the shorter: a criterion added or removed is a difference like any
	// other.
	Binding string
	Closing string
}

// CriteriaDrift reports every position at which the list that binds and the
// list a close read differ.
//
// It never says which is right, and no caller may read it as saying so. No
// program can tell a criterion that was reworded from one that was weakened,
// so the tool shows the difference and leaves the judgment to a person; no
// gate refuses on it (see Close).
//
// A close that recorded no list reports nothing. That is the absence of a
// second list to compare rather than a finding that the two agree.
//
// Whitespace is normalized before the comparison and the texts are reported
// as written, so a reflowed line is not a difference while a reworded one is
// shown in the wording a reviewer will recognize.
func CriteriaDrift(binding, closing []Criterion) []CriteriaChange {
	if len(closing) == 0 {
		return nil
	}
	var out []CriteriaChange
	for i := range max(len(binding), len(closing)) {
		b, haveB := criterionAt(binding, i)
		c, haveC := criterionAt(closing, i)
		if haveB && haveC && normalized(b.Text) == normalized(c.Text) && slices.Equal(b.Command, c.Command) {
			continue
		}
		out = append(out, CriteriaChange{
			Criterion: i,
			Binding:   obligation(b, haveB),
			Closing:   obligation(c, haveC),
		})
	}
	return out
}

// criterionAt reads one position of a list, reporting whether the list is
// long enough to hold it. A position a list does not have is a criterion
// added or removed, which is a difference rather than an empty criterion.
func criterionAt(criteria []Criterion, i int) (Criterion, bool) {
	if i < 0 || i >= len(criteria) {
		return Criterion{}, false
	}
	return criteria[i], true
}

// obligation renders one criterion for a person to read: its text as
// written, and the command that settles it where there is one. A position
// neither list holds renders empty.
func obligation(c Criterion, have bool) string {
	if !have {
		return ""
	}
	if len(c.Command) == 0 {
		return c.Text
	}
	return fmt.Sprintf("%s [%s]", c.Text, strings.Join(c.Command, " "))
}

// driftReason is the difference as the event records it, so the log carries
// what a reader needs without having to find the two lists again -- one of
// which lives on a branch that may be gone by the time anybody asks. A close
// whose criteria match the ones that bind records nothing.
func driftReason(id string, changes []CriteriaChange) string {
	if len(changes) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "the criteria this close read differ from the ones %s is bound by, which is recorded and not adjudicated:", id)
	for _, ch := range changes {
		fmt.Fprintf(&b, "\ncriterion %d binds %s and the close read %s",
			ch.Criterion, sideOrNothing(ch.Binding), sideOrNothing(ch.Closing))
	}
	return b.String()
}

// sideOrNothing renders one side of a difference, naming a criterion the list
// does not have rather than rendering it as an empty pair of quotes.
func sideOrNothing(text string) string {
	if text == "" {
		return "nothing"
	}
	return strconv.Quote(text)
}

// normalized collapses the whitespace inside a criterion's text, so that
// reflowing a line is not a change to the obligation it states.
func normalized(text string) string { return strings.Join(strings.Fields(text), " ") }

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
//
// The edge is not carried. Whether a particular edge closes again depends on
// the status the withdrawal folded the prerequisite back to, which this
// package does not predict for Retraction's reason; what holds a dependent now
// is Graph.Unresolved's answer, asked of the board as it stands.
type Dependent struct {
	Task string

	// Status and Claimant are the dependent's own, so that a reader can tell
	// work still under way from work that has already merged without asking
	// the board a second question.
	Status   Status
	Claimant string
}

// ClaimedDependents lists the tasks that declare a blocker on id and whose own
// work has started: claimed, merged, or accepted.
//
// Merged and accepted count as started, and that is the point of the list
// rather than a widening of it. A dependent that shipped on the strength of
// the judgment being withdrawn is the one somebody most needs to be told
// about, and a test for a live claim would pass over it: the fold reports such
// a task as shipped or accepted while keeping the claimant that started it. A
// task nobody has started is left out, there being no work done against the
// judgment and so nothing for anybody to decide.
//
// A dependent is named once however many edges it declares, because what a
// reader does with the list is decide about the task. The order is the ids',
// not a map's, so two readers of one log agree about what it said.
//
// It is exported because the finding outlives the call. Reconciliation reports
// one per dependent long after the retraction landed and from the log alone,
// so this has to be a question about a board rather than something only the
// writer of the event could answer.
func ClaimedDependents(g Graph, st map[string]State, id string) []Dependent {
	var out []Dependent
	for _, dependent := range slices.Sorted(maps.Keys(g.nodes)) {
		waits := slices.ContainsFunc(g.nodes[dependent].blockers, func(b Blocker) bool { return b.Task == id })
		if !waits || !started(st[dependent].Status) {
			continue
		}
		out = append(out, Dependent{
			Task:     dependent,
			Status:   st[dependent].Status,
			Claimant: st[dependent].Claimant,
		})
	}
	return out
}

// started reports whether anybody has begun work on a task, which is what
// makes it a dependent worth reporting.
func started(s Status) bool {
	switch s {
	case StatusInProgress, StatusShipped, StatusDone:
		return true
	default:
		return false
	}
}

// Retract withdraws a task's acceptance, which is the `retract` verb.
//
// The fold returns the task to the status it held before the judgment -- in
// the ordinary case the claim it was accepted from, which stands, so the
// claimant can put the work right and close again. A task whose acceptance was
// backfilled goes back to being a draft, there having been no claim before it.
//
// Only an accepted task has an acceptance to withdraw. A claimed task's last
// advancing judgment is the claim, and giving that up is Unclaim's act, with
// its own reason and its own message: the fold's {StatusInProgress, Retracted}
// row withdraws the claim rather than restoring a prior status, so a retraction
// that took a claimed task would quietly release it instead. Under every other
// status a Retracted event folds to no change at all, which would put a
// withdrawal in the log that withdrew nothing.
//
// That refusal carries no name and no force can reach it, unlike the claim and
// close gates'. A force lets somebody past a gate that is holding up work
// which ought to proceed; here there is no work to let past, because a task
// with no judgment has nothing to withdraw and the event would change nothing.
//
// Dependents are reported and never cascaded: unwinding work other agents
// started is worse than surfacing it, so the retraction succeeds, the
// dependents are left exactly as they are, and the judgment about them stays
// with a person (design, "Retraction is an explicit event").
//
// As in Claim and Close, the gate is evaluated against the state d folded and
// the append is made at the tip d was read at, so of two retractions decided
// from one read exactly one lands and the other is ErrLostRace with nothing
// written. A retraction that does not land reports nothing, so that no caller
// can print dependents for an event the log does not hold.
func Retract(l *Log, d Folded, g Graph, id, actor, reason string) (Retraction, error) {
	if err := named(id, actor); err != nil {
		return Retraction{}, err
	}
	if strings.TrimSpace(reason) == "" {
		return Retraction{}, errors.New("withdrawing a judgment records why it no longer stands, and no reason was given")
	}
	switch status := d.states[id].Status; status {
	case StatusDone:
	case StatusInProgress:
		return Retraction{}, fmt.Errorf("%w: %s is claimed and holds no acceptance to withdraw: giving up a claim is the release verb",
			ErrRefused, id)
	default:
		return Retraction{}, fmt.Errorf("%w: %s is %s and holds no acceptance to withdraw",
			ErrRefused, id, statusName(status))
	}
	if err := l.AppendAt(d.tip, Event{Task: id, Kind: Retracted, Actor: actor, Reason: reason}); err != nil {
		return Retraction{}, err
	}
	return Retraction{Task: id, Dependents: ClaimedDependents(g, d.states, id)}, nil
}

// Force records an override of one refusal a gate raised. It is the design's
// escape hatch, and the point of it is not to make the gate unbreakable but
// to make breaking it leave a mark: a gate with no hatch gets routed around
// outside the tool, where nothing records it at all.
//
// It records the override and does not act on it. The claim or close that
// follows is an ordinary one, which finds the refusal covered; keeping the
// two apart is what makes the exception a line in the log rather than a flag
// on a command.
//
// The refusal named must be one the gate raised in this call, and the refusal
// the gate raised carries its subject -- which prerequisite, which claimant --
// so an override is as narrow as the reason for it.
//
// The gate is named because a refusal belongs to one of them. Every name is
// namespaced by its operation, so a force quoting a claim:* refusal can
// neither satisfy a close gate nor lapse against one, and naming the gate is
// what keeps the check above about the gate actually being forced: without it
// a legitimate override of a close refusal would be refused for not being
// something the claim gate raised (owner, 2026-12-11).
func Force(l *Log, d Folded, g Graph, defs map[string]Def, op GateOp, id, actor, reason, overrides string) error {
	if err := named(id, actor); err != nil {
		return err
	}
	if strings.TrimSpace(reason) == "" {
		return errors.New("a force records why the gate was overridden, and no reason was given")
	}
	if strings.TrimSpace(overrides) == "" {
		return errors.New("a force names the refusal it overrides, and no refusal was named")
	}
	raised, err := gateRefusals(op, g, defs, d.states, id)
	if err != nil {
		return err
	}
	if !raises(raised, overrides) {
		return fmt.Errorf("%w: a force names a refusal the gate raised, and the %s gate did not raise %q for %s: it raised %s",
			ErrRefused, op, overrides, id, raisedNames(raised))
	}
	return l.AppendAt(d.tip, Event{Task: id, Kind: Forced, Actor: actor, Reason: reason, Overrides: overrides})
}

// gateRefusals is one named gate's refusals, for the two callers that ask
// about a gate rather than implement one: Force, which checks that the
// refusal it is asked to override is one that gate raised, and Unlapsed,
// which asks both.
//
// A gate this binary does not have is a usage error and not a refusal. A
// force naming one is a command nobody could have meant, and answering it
// with ErrRefused would put a typo on the footing the exit-code contract
// keeps for an unmet gate.
func gateRefusals(op GateOp, g Graph, defs map[string]Def, st map[string]State, id string) ([]Refusal, error) {
	switch op {
	case OpClaim:
		return ClaimRefusals(g, defs, st, id), nil
	case OpClose:
		return CloseRefusals(g, defs, st, id), nil
	default:
		return nil, fmt.Errorf("a force names the gate it overrides, and %q is not a gate this binary has", op)
	}
}

// Unlapsed lists the overrides recorded on a task that still stand: the
// refusals a Forced event named that a gate would raise again now. The rest
// have lapsed and are not reported.
//
// Both gates are asked. An override names one gate's refusal and the names
// cannot be mistaken for one another, so asking the claim gate alone would
// report every close override as lapsed from the moment it was written --
// which is the one way an override can disappear without the refusal it
// covers having stopped holding.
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
	raised := slices.Concat(ClaimRefusals(g, defs, st, id), CloseRefusals(g, defs, st, id))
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
