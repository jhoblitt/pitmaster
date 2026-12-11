package task

import (
	"fmt"
	"slices"
)

// Status is a task's derived state. It is folded from the log and never
// stored: a stored status is a field that drifts from the events it claims to
// summarize, and this tool exists because that drift reached 32% in nine days
// of hand-kept records.
//
// The zero Status is not a state a task reaches. It means the log holds
// events for the task but has never registered it: Fold keeps such a task on
// the board rather than dropping its events, and reports no status for it,
// since reporting one would invent the registration the log is missing.
type Status string

// The derived states. Each stored value reaches JSON and the flood bar, so it
// is fixed.
const (
	// StatusDraft is a registered task. Whether what finished means for it is
	// written down yet is not something the log can answer.
	StatusDraft Status = "draft"

	// StatusBlocked is a task an unresolved blocker holds, and StatusReady a
	// task whose blockers are resolved and that nobody has claimed. Neither is
	// a judgment the log can reach on its own: both are claims about a task's
	// criteria and its blockers, which live in the definitions and the graph,
	// so the fold leaves a registered task a draft and the layer holding the
	// definitions refines it from there. The table below still answers for
	// Blocked, which nothing folds a task into, because a status that can
	// reach it needs an answer.
	//
	// The fold does write Ready, for the one event that says it directly: a
	// withdrawn claim leaves a task nobody holds. It is still only half an
	// answer -- a blocker may have closed behind the claim, or the criteria
	// may have been deleted -- so Graph.Refine re-asks the definitions' half
	// for a task it finds at Ready, exactly as it does for a draft.
	StatusBlocked Status = "blocked"
	StatusReady   Status = "ready"

	// StatusInProgress is a claimed task.
	StatusInProgress Status = "in_progress"

	// StatusShipped is a task whose pull request has merged and that nobody
	// has accepted. It is a status of its own, and that is the point of this
	// tool: in the records it replaces, work that had merged and work still
	// under way looked identical, so 18 finished tasks sat unaccepted and
	// nothing said so.
	StatusShipped Status = "shipped"

	// StatusDone is a task accepted against its criteria. Only a Retracted
	// event takes a task back out of it.
	StatusDone Status = "done"
)

// statusUnregistered is the zero Status: see Status. It is a key of the fold's
// table, not a status reported for a task the log registered.
const statusUnregistered Status = ""

// State is what the log says about one task, and the whole of what it says.
type State struct {
	// Status is the task's derived state.
	Status Status

	// Claimant is the actor of the latest claim, and empty where no claim
	// stands. A Retracted event met by a claimed task withdraws the claim and
	// clears it (controller, 2026-12-11), which is how a task whose
	// implementer died mid-way becomes claimable again without a force.
	// Released does not: it names a blocker opening and says nothing about
	// the claim on the task it names (owner, 2026-12-10).
	Claimant string

	// ForcedOver names every refusal a Forced event on this task overrode, in
	// the log's order and once each. It is every override and not the latest
	// one, so a second force cannot erase the record of the first.
	//
	// Whether an override still stands is not a question the log can answer:
	// a force lapses when the refusal it names stops holding, and deciding
	// that takes the definitions and the blocker graph. Unlapsed asks it.
	ForcedOver []string

	// DefHash pins the definition the task's current judgment was made
	// against. A close sets it and a withdrawal clears it; no other kind
	// touches it, so a later event cannot quietly re-point a judgment that
	// was made against something else.
	DefHash string

	// Forced reports that the task's state rests on an override. It is never
	// cleared: an exception that disappears on the next ordinary event is an
	// exception nobody can audit.
	Forced bool
}

// Fold derives every task's state from the log.
//
// Order is the log's. Not a timestamp -- an event carries no time, by design
// -- and not any field an event does carry: Parent records the tip an event
// was appended at, and the fold does not read that either. The log's order is
// the one a reader can check; an order assembled from self-reported fields is
// the one an agent, or a clock, gets wrong.
//
// Nothing is dropped. An event for a task the log never registered keeps its
// entry, with the zero Status reporting the missing registration, because
// losing state quietly is the failure this design refuses everywhere. The
// log's adoption boundary is the one event that folds into no task's state,
// and only because it names no task.
//
// Fold panics on a (status, kind) pair the table does not list. That is a
// defect in this package rather than something a user typed -- the kinds are
// frozen, and the log's integrity is checked before a fold sees it -- and the
// alternative, keeping the status the pair met, is a fold that reports state
// it does not know.
func Fold(events []Event) map[string]State {
	folded := make(map[string]folding, len(events))
	for i := range events {
		e := &events[i]
		if e.Task == "" {
			continue
		}
		f := folded[e.Task]
		f.apply(e)
		folded[e.Task] = f
	}

	states := make(map[string]State, len(folded))
	for id, f := range folded {
		states[id] = f.state
	}
	return states
}

// folding is one task's accumulator: the state Fold returns, plus the history
// a withdrawal needs.
type folding struct {
	state State

	// prior is the status the task held before state.Status. Withdrawing a
	// judgment returns the task there, and the log does not carry it: a
	// Retracted event records that a judgment was withdrawn, not what it was
	// withdrawn to.
	prior Status
}

// apply folds one event into the task's state. The event is read through a
// pointer to keep the fold from copying a whole Event per log line, and
// nothing here writes through it.
func (f *folding) apply(e *Event) {
	out, ok := transitions[pair{f.state.Status, e.Kind}]
	if !ok {
		panic(fmt.Sprintf("task: the fold has no rule for status %q meeting event kind %q", f.state.Status, e.Kind))
	}
	f.record(e)

	next := out.next
	switch {
	case out.restore:
		// A judgment is reached from somewhere, and withdrawing it sends the
		// task back there. An adoption close is the one judgment with nothing
		// before it, and what it closed is a registered task once the
		// judgment is gone.
		next = f.prior
		if next == statusUnregistered {
			next = StatusDraft
		}
		f.state.DefHash = ""
	case next == statusUnregistered:
		next = f.state.Status
	}
	if out.unclaim {
		f.state.Claimant = ""
	}
	if next != f.state.Status {
		f.prior = f.state.Status
		f.state.Status = next
	}
}

// record copies out of e the facts its kind carries. What an event says
// happened does not depend on the status it met, so none of this varies by
// pair -- only the status does, and the table owns that, clearing a field
// included. The latest event of a kind supersedes the earlier ones, which is
// what folding in log order means; an override is the exception, because
// every one of them is kept.
func (f *folding) record(e *Event) {
	switch e.Kind {
	case Claimed:
		f.state.Claimant = e.Actor
	case Done, ClosedAtAdoption:
		f.state.DefHash = e.DefHash
	case Forced:
		f.state.Forced = true
		// A force naming no refusal cannot lapse and matches nothing, so it
		// is not added to a list every reader takes as refusal names;
		// Forced, above, is what keeps it visible.
		if e.Overrides != "" && !slices.Contains(f.state.ForcedOver, e.Overrides) {
			f.state.ForcedOver = append(f.state.ForcedOver, e.Overrides)
		}
	case Registered, Shipped, Released, Retracted, Adoption:
		// These carry nothing the state keeps beyond the status the table
		// decides.
	}
}

// pair is a rule's key: the status a task holds, and the kind of the event
// that meets it.
type pair struct {
	status Status
	kind   EventKind
}

// outcome is what one pair does to the status.
type outcome struct {
	// next is the status the pair folds to.
	next Status

	// restore returns the task to the status it held before its current one.
	// Withdrawing a judgment is the only thing that does it.
	restore bool

	// unclaim clears the claimant, for the one pair whose event withdraws the
	// claim itself rather than a judgment reached after it. It is a property
	// of the pair and not of the kind: the same Retracted event met by an
	// accepted task withdraws the acceptance, and the claim that reached it
	// stands.
	unclaim bool
}

// to folds a task to status s, keep leaves the status where it is -- the
// event is recorded and the task does not move -- backToPrior withdraws a
// judgment, and unclaimed withdraws a claim.
func to(s Status) outcome { return outcome{next: s} }

var (
	keep        = outcome{}
	backToPrior = outcome{restore: true}

	// unclaimed withdraws a claim: nobody holds the task and it is startable
	// again. It names Ready outright rather than restoring the status the
	// claim was taken from, because the fold carries one level of undo and a
	// retraction can be the second: after a withdrawn acceptance the slot
	// holds done, and restoring through it would advance the task to done on
	// the event that was meant to let go of it.
	unclaimed = outcome{next: StatusReady, unclaim: true}
)

// transitions is the fold's whole table: every status, including the zero one,
// against every kind the log holds. The pairs that look impossible are written
// out with the rest, because a pair with no rule is a pair answered by
// default, and "keep the status" is the default that let a merged,
// unaccepted task read as live work in the records this tool replaces.
//
// The completeness of this table is checked at init.
var transitions = map[pair]outcome{
	// A task the log has never registered. Its events are kept and their
	// facts recorded, but no status is reported: one here would be a
	// registration this package invented. Only a registration, or the
	// adoption close through which a task finished before the log existed
	// enters it, gives such a task a status.
	{statusUnregistered, Registered}:       to(StatusDraft),
	{statusUnregistered, Claimed}:          keep,
	{statusUnregistered, Shipped}:          keep,
	{statusUnregistered, Done}:             keep,
	{statusUnregistered, Released}:         keep,
	{statusUnregistered, Retracted}:        keep,
	{statusUnregistered, Forced}:           keep,
	{statusUnregistered, ClosedAtAdoption}: to(StatusDone),
	{statusUnregistered, Adoption}:         keep,

	// Registered, and the fold cannot see whether criteria exist for it.
	{StatusDraft, Registered}: keep, // a second registration says nothing new
	{StatusDraft, Claimed}:    to(StatusInProgress),
	{StatusDraft, Shipped}:    to(StatusShipped),
	{StatusDraft, Done}:       to(StatusDone),
	// A blocker opening does not make a draft ready: ready means the criteria
	// exist and every blocker is resolved, and the log holds neither fact.
	{StatusDraft, Released}:         keep,
	{StatusDraft, Retracted}:        keep, // no judgment to withdraw
	{StatusDraft, Forced}:           keep,
	{StatusDraft, ClosedAtAdoption}: to(StatusDone),
	{StatusDraft, Adoption}:         keep,

	// Held by an unresolved blocker. The fold does not put a task here (see
	// StatusBlocked), and these rows are what a Released event is for: it
	// records a prerequisite's release condition, merged or done, being met.
	{StatusBlocked, Registered}: keep,
	// The claim gate refuses a blocked task. The fold is not the gate and
	// does not re-judge what the log says happened.
	{StatusBlocked, Claimed}:          to(StatusInProgress),
	{StatusBlocked, Shipped}:          to(StatusShipped),
	{StatusBlocked, Done}:             to(StatusDone),
	{StatusBlocked, Released}:         to(StatusReady),
	{StatusBlocked, Retracted}:        keep,
	{StatusBlocked, Forced}:           keep,
	{StatusBlocked, ClosedAtAdoption}: to(StatusDone),
	{StatusBlocked, Adoption}:         keep,

	// Startable and unclaimed.
	{StatusReady, Registered}:       keep,
	{StatusReady, Claimed}:          to(StatusInProgress),
	{StatusReady, Shipped}:          to(StatusShipped),
	{StatusReady, Done}:             to(StatusDone),
	{StatusReady, Released}:         keep, // another blocker opening changes nothing
	{StatusReady, Retracted}:        keep,
	{StatusReady, Forced}:           keep,
	{StatusReady, ClosedAtAdoption}: to(StatusDone),
	{StatusReady, Adoption}:         keep,

	// Claimed.
	{StatusInProgress, Registered}: keep,
	{StatusInProgress, Claimed}:    to(StatusInProgress), // the later claim holds it, because the log's order decides
	{StatusInProgress, Shipped}:    to(StatusShipped),
	{StatusInProgress, Done}:       to(StatusDone),
	{StatusInProgress, Released}:   keep,
	// Giving up a claim. Retracted withdraws the task's last advancing
	// judgment, whichever it was, and on a claimed task that judgment is the
	// claim (controller, 2026-12-11, extending the owner's ruling on
	// Released and Retracted). Without this row a claim could never be given
	// up, and an implementer dying mid-task -- routine here -- would leave
	// the task in progress for ever, reachable only through a force.
	{StatusInProgress, Retracted}:        unclaimed,
	{StatusInProgress, Forced}:           keep,
	{StatusInProgress, ClosedAtAdoption}: to(StatusDone),
	{StatusInProgress, Adoption}:         keep,

	// Merged, and nobody has accepted it.
	{StatusShipped, Registered}: keep,
	// The acceptance path, and it is legal: accepting a shipped task starts
	// by claiming it, which is how every task that merged before this tool
	// existed gets accepted.
	{StatusShipped, Claimed}: to(StatusInProgress),
	// A task spans as many pull requests as it takes, so a second merge is
	// ordinary and leaves the task where it is.
	{StatusShipped, Shipped}:          to(StatusShipped),
	{StatusShipped, Done}:             to(StatusDone),
	{StatusShipped, Released}:         keep,
	{StatusShipped, Retracted}:        keep,
	{StatusShipped, Forced}:           keep,
	{StatusShipped, ClosedAtAdoption}: to(StatusDone),
	{StatusShipped, Adoption}:         keep,

	// Accepted. Only a withdrawal takes a task out of done: a status an
	// ordinary event could leave would make acceptance reversible with
	// nothing in the log saying it had been reversed.
	{StatusDone, Registered}:       keep,
	{StatusDone, Claimed}:          keep,           // the claimant changes; the judgment does not
	{StatusDone, Shipped}:          keep,           // a follow-up pull request merging after acceptance
	{StatusDone, Done}:             to(StatusDone), // a second judgment supersedes, and pins its own definition
	{StatusDone, Released}:         keep,
	{StatusDone, Retracted}:        backToPrior,
	{StatusDone, Forced}:           keep,
	{StatusDone, ClosedAtAdoption}: keep, // already closed
	{StatusDone, Adoption}:         keep,
}

// statuses is the whole domain of the table's first key.
var statuses = []Status{
	statusUnregistered, StatusDraft, StatusBlocked, StatusReady,
	StatusInProgress, StatusShipped, StatusDone,
}

// kinds is the whole domain of the table's second key. event.go's constant
// block is the source; a kind added there and left out here still cannot be
// folded quietly, because Fold panics on a pair with no rule.
var kinds = []EventKind{
	Registered, Claimed, Shipped, Done, Released,
	Retracted, Forced, ClosedAtAdoption, Adoption,
}

// The table is checked the moment the package loads, rather than whenever a
// log happens to reach a hole in it. A hand-written table of 63 rows is
// exactly the place a pair goes missing, and the fold's contract is that no
// pair is left to a default.
func init() {
	for _, status := range statuses {
		for _, kind := range kinds {
			if _, ok := transitions[pair{status, kind}]; !ok {
				panic(fmt.Sprintf("task: the fold table has no rule for status %q meeting event kind %q", status, kind))
			}
		}
	}
	if want := len(statuses) * len(kinds); len(transitions) != want {
		panic(fmt.Sprintf("task: the fold table holds %d rules for %d pairs, so one of them names a status or a kind that does not exist",
			len(transitions), want))
	}
}
