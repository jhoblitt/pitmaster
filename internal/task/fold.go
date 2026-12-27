package task

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Status is a task's derived state. It is folded from the log and never
// stored: a stored status is a field that drifts from the events it claims to
// summarize, and this tool exists because that drift reached 32% in nine days
// of hand-kept records.
//
// The zero Status is not a state a task reaches. It means the log holds
// events for the task but has never added it: Fold keeps such a task on the
// board rather than dropping its events, and reports no status for it, since
// reporting one would invent the definition the log is missing.
type Status string

// The derived states. Each stored value reaches the board's JSON, so it is
// fixed.
const (
	// StatusDraft is a task the log holds a definition for that says nothing
	// yet about what finishing it means.
	StatusDraft Status = "draft"

	// StatusBlocked is a task another task holds: a dependency that is not done,
	// or one it conflicts with that is in progress. StatusReady is a task whose
	// dependencies are all done, that conflicts with nothing in progress, and
	// that nobody has started. Neither is a
	// judgment the status fold reaches on its own: both are claims about the
	// task's criteria and its dependencies, which are folded beside the status
	// and are read together by Board.Status. The table below still answers for
	// Blocked, because a status that can be reported needs an answer for every
	// kind.
	//
	// The fold does write Ready, for the one event that says it directly: a
	// claim given up leaves a task nobody holds. It is still only half an
	// answer -- a dependency may have opened behind the claim, or the criteria
	// may have been deleted -- so Board.Status re-asks the definition's half
	// for a task it finds at Ready, exactly as it does for a draft.
	StatusBlocked Status = "blocked"
	StatusReady   Status = "ready"

	// StatusInProgress is a task somebody has started.
	StatusInProgress Status = "in_progress"

	// StatusShipped is a task whose work has merged and that nobody has
	// accepted. It is a status of its own, and that is the point of this tool:
	// in the records it replaces, work that had merged and work still under
	// way looked identical, so eighteen finished tasks sat unaccepted and
	// nothing said so.
	StatusShipped Status = "shipped"

	// StatusDone is a task accepted against its criteria. A Retracted event
	// takes a task back out of it, and so does a Removed one, which the remove
	// verb refuses to write.
	StatusDone Status = "done"

	// StatusRemoved is a task taken off the board, which nobody is going to do.
	// It is no part of the work: no total counts it, nothing may be started,
	// recorded or accepted on it, and no live task depends on one. Only a
	// Restored event takes a task back out of it.
	StatusRemoved Status = "removed"
)

// statusUnadded is the zero Status: see Status. It is a key of the fold's
// table, not a status reported for a task the log holds a definition for.
const statusUnadded Status = ""

// State is what the log says about where one task stands, and the whole of
// what it says. What the task IS is the Def folded beside it.
type State struct {
	// Status is the task's derived state, before Board.Status re-asks the
	// definition's half of it.
	Status Status

	// Claimant is the actor of the latest start, and empty where no claim
	// stands. A Stopped event clears it, which is how a task whose implementer
	// died mid-way becomes startable again without a force.
	Claimant string

	// ForcedOver names every refusal a Forced event on this task overrode, in
	// the log's order and once each. It is every override and not the latest
	// one, so a second force cannot erase the record of the first.
	//
	// Each name is a FACT and not a gate's view of one, so membership here is
	// what a later gate tests: an override recorded by a start covers the same
	// fact at the acceptance (gate.go, Refusal.Name, notOverridden). A log
	// written before that change holds names that begin with the act, which no
	// gate matches any more and which print as they stand.
	//
	// Whether an override still stands is not a question the log alone
	// answers: a force lapses when the refusal it names stops holding, and
	// deciding that takes the dependencies and the criteria. Unlapsed asks it.
	ForcedOver []string

	// CriteriaPin pins the acceptance criteria the task's current judgment was
	// made against. A close sets it, and a withdrawal and a removal clear it; no
	// other kind touches it, so a later event cannot quietly re-point a judgment
	// that was made against something else.
	CriteriaPin string

	// Merged reports that the log holds a Shipped event for the task, whatever
	// has happened to it since. Status does not say so for long: a start takes a
	// shipped task out of StatusShipped. Nothing clears it, because nothing
	// un-ships (reconcile.go, Sync).
	Merged bool

	// Withdrawal is who took back the task's acceptance and why, from the event
	// that did it, and nil where none was taken back or a later close accepted the
	// task again.
	Withdrawal *Withdrawal

	// Removal is what the latest Removed event says, and empty once a Restored
	// one has answered it. It speaks for a task whose Status is StatusRemoved.
	Removal Removal

	// Forced reports that the task's state rests on an override. It is never
	// cleared: an exception that disappears on the next ordinary event is an
	// exception nobody can audit.
	Forced bool
}

// Withdrawal is who took back a task's acceptance, and why.
type Withdrawal struct {
	Actor  string `yaml:"actor"`
	Reason string `yaml:"reason"`
}

// String says both, for the end of a message about the acceptance.
func (w *Withdrawal) String() string {
	return fmt.Sprintf("withdrawn by %s: %s", claimantName(w.Actor), recordedReason(w.Reason))
}

// Removal is who took a task off the board, and why.
type Removal struct {
	Actor  string
	Reason string
}

// Fold derives every task's definition and state from the log.
//
// One pass and one accumulator per task, because one log carries both halves:
// a task's definition is folded from events the way its status is, and reading
// the stream twice would make it possible for the two answers to be about
// different reads of it. The halves are kept apart where it matters -- two
// tables, below -- because a definition event's effect does not depend on the
// status it met, and writing one answer out per status would bury the few
// rows that are not "keep it where it is".
//
// Order is the log's. Not a timestamp -- an event carries no time, by design
// -- and not any field an event does carry: Parent records the tip an event
// was appended at, and the fold does not read that either. The log's order is
// the one a reader can check; an order assembled from self-reported fields is
// the one an agent, or a clock, gets wrong.
//
// Nothing is dropped. An event for a task no Added event ever defined keeps
// its entry, with the zero Status reporting the missing definition, because
// losing state quietly is the failure this design refuses everywhere.
//
// Fold panics on a combination no table lists: a (status, kind) pair for the
// status half, a kind for the definition half. That is a defect in this
// package rather than something a user typed -- the kinds are frozen, and the
// log's integrity is checked before a fold sees it -- and the alternative,
// keeping what the combination met, is a fold that reports state it does not
// know.
func Fold(events []Event) Board {
	folded := make(map[string]*folding, len(events))
	var between conflicts
	var meant waivers
	for i := range events {
		e := &events[i]
		if e.Task == "" {
			continue
		}
		key := NormalizeID(e.Task)
		f, held := folded[key]
		if !held {
			// The spelling the board echoes back is the one the definition was
			// added under. Until one is, it is the first spelling the log used
			// for the task, so that an event naming `t-9` before anything
			// defined `T-9` is still reported under a name somebody typed.
			f = &folding{def: Def{ID: e.Task}, place: i}
			folded[key] = f
		}
		if e.Kind == Added && !f.declared {
			f.place = i
		}
		f.apply(e, meant.pending)
		between.apply(e)
		meant.apply(e, f.state.Status)
	}
	between.share(folded)
	// Every task's status and what holds it are decided here, once, rather
	// than when somebody asks: a board folded from a log that holds a
	// dependency cycle has to be renderable, and a question answered by
	// recursion at query time would run the stack out on one (board.go,
	// resolve).
	b := Board{tasks: folded, waived: meant.waived}
	b.resolve()
	return b
}

// folding is one task's accumulator: its definition, where it stands, and the
// history a withdrawal needs.
type folding struct {
	def   Def
	state State

	// declared reports that an Added event defined the task. A task with
	// events and no Added is kept and reported, and nothing invents the
	// definition it is missing.
	declared bool

	// place is where in the log the board got the task: the event that added it,
	// and until there is one the first that names it.
	place int

	// answers is the latest result recorded for each of the task's criteria,
	// by criterion name. Recording the same criterion twice is not an error:
	// the later answer is the one the gate reads and the earlier one stays in
	// the log, because a criterion that failed on Monday and passed on
	// Wednesday is a true account of what happened.
	//
	// A withdrawal marks every one of them and drops none (answer.outdated). A
	// second judgment on what the withdrawn one read would restore it with nobody
	// having looked again, so each criterion is to be answered since. The next
	// acceptance ends that (settle).
	answers map[string]answer

	// status is what the board reports: the fold's status refined by the
	// definition's half of the question, and unresolved the dependencies that
	// are not done. Both are decided when the board is folded and read
	// thereafter (board.go, resolve).
	status     Status
	unresolved []string

	// cyclic reports that the task waits on something that waits on it. Every
	// task in such a loop is held, and a loop that nothing reported would be a
	// board whose tasks are all blocked with nothing saying why.
	cyclic bool

	// prior is the status the task held before state.Status. Withdrawing a
	// judgment returns the task there, and the log does not carry it: a
	// Retracted event records that a judgment was withdrawn, not what it was
	// withdrawn to.
	prior Status
}

// answer is the latest result recorded for one criterion.
type answer struct {
	result Result

	// outdated reports that an acceptance of the task was withdrawn after the
	// result was recorded, and that no acceptance since has rested on it
	// (settle).
	outdated bool
}

// apply folds one event into the task, over being the refusals overridden for it
// (waivers.pending). The event is read through a pointer to keep the fold from
// copying a whole Event per log line, and nothing here writes through it.
func (f *folding) apply(e *Event, over []string) {
	out, ok := transitions[pair{f.state.Status, e.Kind}]
	if !ok {
		panic(fmt.Sprintf("task: the fold has no rule for status %q meeting event kind %q", f.state.Status, e.Kind))
	}
	define, ok := definitions[e.Kind]
	if !ok {
		panic(fmt.Sprintf("task: the fold has no definition rule for event kind %q", e.Kind))
	}
	define(f, e)
	f.record(e, over)

	next := out.next
	switch {
	case out.restore:
		// A judgment is reached from somewhere, and withdrawing it sends the
		// task back there.
		next = f.prior
		if next == statusUnadded {
			next = StatusDraft
		}
		f.state.Withdrawal = &Withdrawal{Actor: e.Actor, Reason: e.Reason}
		for criterion, held := range f.answers {
			held.outdated = true
			f.answers[criterion] = held
		}
	case out.merged != statusUnadded && f.state.Merged:
		next = out.merged
	case next == statusUnadded:
		next = f.state.Status
	}
	if out.unclaim {
		f.state.Claimant = ""
	}
	if out.unpin {
		f.state.CriteriaPin = ""
	}
	if next != f.state.Status {
		f.prior = f.state.Status
		f.state.Status = next
	}
}

// record copies out of e the facts about where the task stands that its kind
// carries. What an event says happened does not depend on the status it met,
// so none of this varies by pair -- only the status does, and the table owns
// that, clearing a field included. The latest event of a kind supersedes the
// earlier ones, which is what folding in log order means; an override is the
// exception, because every one of them is kept.
func (f *folding) record(e *Event, over []string) {
	switch e.Kind {
	case Started:
		f.state.Claimant = e.Actor
	case Closed:
		f.state.CriteriaPin = e.CriteriaPin
		f.state.Withdrawal = nil
		f.settle(over)
	case Forced:
		f.state.Forced = true
		// One override is one event, so a --force that waived three refusals
		// folds through here three times and the set accumulates all three
		// (gate.go, cleared).
		//
		// A force naming no refusal cannot lapse and matches nothing, so it is
		// not added to a list every reader takes as refusal names; Forced,
		// above, is what keeps it visible.
		if e.Overrides != "" && !slices.Contains(f.state.ForcedOver, e.Overrides) {
			f.state.ForcedOver = append(f.state.ForcedOver, e.Overrides)
		}
	case Shipped:
		f.state.Merged = true
	case Removed:
		f.state.Removal = Removal{Actor: e.Actor, Reason: e.Reason}
	case Restored:
		f.state.Removal = Removal{}
	case Added, Depended, Undepended, Conflicted, Unconflicted, CriteriaSet, Tagged, Untagged, Prioritized,
		Stopped, Recorded, Retracted:
		// These carry nothing about where the task stands beyond the status
		// the table decides and the definition the other table writes.
	}
}

// settle makes every answer the task holds count again, now that an acceptance
// rests on them, except to a criterion that acceptance was forced past: that one
// was accepted without an answer, and goes on being reported so (gate.go,
// Unlapsed).
//
// The gate lets no other outdated answer through, so this changes what is read
// only in a log whose acceptance an older gate gave on the old answers. That
// acceptance stands, and what it rested on reads as it did when it was given.
func (f *folding) settle(over []string) {
	for criterion, held := range f.answers {
		forced := Refusal{Kind: RefusalUncovered, Subject: criterion}.Name()
		held.outdated = held.outdated && slices.Contains(over, forced)
		f.answers[criterion] = held
	}
}

// defEffect is what one kind of event does to the task's definition.
type defEffect func(f *folding, e *Event)

// definitions is the definition half of the fold: one rule per kind, total
// over the kinds and checked when the package loads.
//
// It is keyed by kind alone. What an event says a task IS does not depend on
// where the task stands -- a dependency added to a shipped task is the same
// dependency -- and a table keyed by the pair would repeat one answer eight
// times for every kind, which is how the rules that are not "nothing" get lost
// among a hundred and thirty rows.
var definitions = map[EventKind]defEffect{
	// The whole definition, which is what `add` writes. A second Added is
	// refused before it is written (Board.Validate); one that reached the log
	// anyway states the definition again, because the alternative is a
	// definition in the log that nothing reads.
	Added: func(f *folding, e *Event) {
		f.declared = true
		f.def.ID = e.Task
		f.def.Title = e.Title
		f.def.Tags = tagMap(e.Tags)
		f.def.Dependencies = dependencyList(e.Dependencies)
		f.def.Criteria = slices.Clone(e.Criteria)
	},

	// A dependency is added once: the list is a set, and a repeated edge is
	// one edge.
	Depended: func(f *folding, e *Event) {
		for _, on := range e.Dependencies {
			if !f.def.DependsOn(on) {
				f.def.Dependencies = append(f.def.Dependencies, on)
			}
		}
	},

	// The removal the fold APPLIES. Nothing is erased: the Depended event
	// stays in the log, and what changes is the set folded out of it. Removing
	// a dependency the task does not hold is a no-op here, the fold being
	// total and unable to refuse anything, and is refused by the verb.
	Undepended: func(f *folding, e *Event) {
		for _, on := range e.Dependencies {
			f.def.Dependencies = slices.DeleteFunc(f.def.Dependencies, func(held string) bool {
				return SameID(held, on)
			})
		}
	},

	// The whole list, in the order it was written. A criterion is named, so
	// the order is presentation rather than identity, and stating the list
	// whole is what keeps it the order somebody wrote.
	CriteriaSet: func(f *folding, e *Event) {
		f.def.Criteria = slices.Clone(e.Criteria)
	},

	Tagged: func(f *folding, e *Event) {
		if f.def.Tags == nil {
			f.def.Tags = make(map[string]string, len(e.Tags))
		}
		for _, t := range e.Tags {
			f.def.Tags[t.Key] = t.Value
		}
	},

	Untagged: func(f *folding, e *Event) {
		for _, t := range e.Tags {
			delete(f.def.Tags, t.Key)
		}
	},

	Prioritized: func(f *folding, e *Event) { f.def.Priority = e.Priority },

	// A result is an answer to one criterion, and the latest answer is the one
	// a gate reads. Both kinds that carry results fold them the same way: the
	// difference between recording and closing is what the status table does,
	// not what the evidence means.
	Recorded: foldResults,
	Closed:   foldResults,

	Started:   nothingDefined,
	Stopped:   nothingDefined,
	Shipped:   nothingDefined,
	Retracted: nothingDefined,
	Forced:    nothingDefined,

	// Taking a task off the board changes nothing about what it is, which is
	// what makes putting it back a whole answer: its tags, its criteria, its
	// dependencies and the results recorded against it are where they were.
	Removed:  nothingDefined,
	Restored: nothingDefined,

	// A conflict is part of two tasks' definitions, and this table writes to the
	// one an event names. The board's set of pairs is what holds them (conflicts).
	Conflicted:   nothingDefined,
	Unconflicted: nothingDefined,
}

// conflict is two tasks that may not be in progress together, by their
// comparison forms in order, so that one pair has one value whichever end it was
// typed from.
type conflict struct{ a, b string }

// conflictOf is the conflict between two tasks.
func conflictOf(id, with string) conflict {
	a, b := NormalizeID(id), NormalizeID(with)
	if b < a {
		a, b = b, a
	}
	return conflict{a: a, b: b}
}

// conflicts is every conflict the log declares and has not dropped, in the order
// they were declared.
//
// It is kept beside the tasks while the log is folded and handed to them
// afterwards, because an event names one task and the fact is about two. Written
// to the task the event names, it would be a one-way edge a second reader had to
// know to look for from the other end; written to both as it was met, it would
// invent an entry for an id nothing has added yet.
type conflicts []conflict

// apply folds one event into the set. A conflict declared twice is one conflict
// and dropping one that is not held is nothing, as with a dependency; a task
// cannot conflict with itself. The verbs refuse all three.
func (c *conflicts) apply(e *Event) {
	for _, with := range e.Conflicts {
		pair := conflictOf(e.Task, with)
		switch {
		case e.Kind == Conflicted && pair.a != pair.b && !slices.Contains(*c, pair):
			*c = append(*c, pair)
		case e.Kind == Unconflicted:
			*c = slices.DeleteFunc(*c, func(held conflict) bool { return held == pair })
		}
	}
}

// share writes each conflict into both of the definitions it is part of, in the
// board's spelling of the other. An end the board holds nothing for has no
// definition to write to, and the end that has one names it by its comparison
// form, no event having said how it is spelled.
func (c *conflicts) share(tasks map[string]*folding) {
	spelling := func(key string) string {
		if f, held := tasks[key]; held {
			return f.def.ID
		}
		return key
	}
	for _, pair := range *c {
		if f, held := tasks[pair.a]; held {
			f.def.Conflicts = append(f.def.Conflicts, spelling(pair.b))
		}
		if f, held := tasks[pair.b]; held {
			f.def.Conflicts = append(f.def.Conflicts, spelling(pair.a))
		}
	}
}

// waivers is which conflicts somebody has waived for as long as the two tasks are
// now in progress together.
//
// ForcedOver does not answer that. It keeps every override for good, and one of a
// conflict is of a single overlap: the one its own act began. The next may come of
// a retraction, which nobody forced, and the name recorded for an earlier one
// would hide it.
type waivers struct {
	// pending is the refusals overridden since the last act. An override is
	// appended ahead of the act it lets through, so the act they are for is the
	// next event.
	pending []string

	waived map[conflict]struct{}
}

// apply folds one event into the set, status being where it left its task. A
// waiver goes in with the act that puts the two in progress together, a start or
// the declaring of the conflict, and out once either of them is not.
func (w *waivers) apply(e *Event, status Status) {
	if e.Kind == Forced {
		w.pending = append(w.pending, e.Overrides)
		return
	}
	pending := w.pending
	w.pending = nil
	if status != StatusInProgress {
		key := NormalizeID(e.Task)
		maps.DeleteFunc(w.waived, func(c conflict, _ struct{}) bool { return c.a == key || c.b == key })
		return
	}
	var kind RefusalKind
	switch e.Kind {
	case Started:
		kind = RefusalConflict
	case Conflicted:
		kind = RefusalViolated
	default:
		return
	}
	for _, name := range pending {
		over, with, _ := strings.Cut(name, refusalSep)
		if RefusalKind(over) != kind {
			continue
		}
		if w.waived == nil {
			w.waived = make(map[conflict]struct{})
		}
		w.waived[conflictOf(e.Task, with)] = struct{}{}
	}
}

// foldResults records each result against the criterion it names.
func foldResults(f *folding, e *Event) {
	if len(e.Results) == 0 {
		return
	}
	if f.answers == nil {
		f.answers = make(map[string]answer, len(e.Results))
	}
	for _, r := range e.Results {
		f.answers[r.Criterion] = answer{result: r}
	}
}

// nothingDefined is the rule for a kind that says nothing about what a task
// is. It is written out per kind rather than left absent, because an absent
// rule is a rule nobody decided.
func nothingDefined(_ *folding, _ *Event) {}

// tagMap reads an event's tags into the map a definition holds. A key given
// twice in one event takes its last value, which is what setting a key twice
// in one act means.
func tagMap(tags []Tag) map[string]string {
	if len(tags) == 0 {
		return nil
	}
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		out[t.Key] = t.Value
	}
	return out
}

// dependencyList reads an event's dependencies into the list a definition
// holds, once each and in the order they were written.
func dependencyList(deps []string) []string {
	if len(deps) == 0 {
		return nil
	}
	out := make([]string, 0, len(deps))
	for _, on := range deps {
		if !slices.ContainsFunc(out, func(held string) bool { return SameID(held, on) }) {
			out = append(out, on)
		}
	}
	return out
}

// pair is a status rule's key: the status a task holds, and the kind of the
// event that meets it.
type pair struct {
	status Status
	kind   EventKind
}

// outcome is what one pair does to the status.
type outcome struct {
	// next is the status the pair folds to, and merged the one it folds to
	// instead for a task whose work has merged, where that is another.
	next   Status
	merged Status

	// restore returns the task to the status it held before its current one.
	// Withdrawing a judgment is the only thing that does it.
	restore bool

	// unclaim clears the claimant, and unpin the criteria a judgment was
	// pinned to.
	unclaim bool
	unpin   bool
}

// to folds a task to status s, keep leaves the status where it is -- the event
// is recorded and the task does not move -- backToPrior withdraws a judgment,
// unclaimed withdraws a claim, and offTheBoard removes the task.
func to(s Status) outcome { return outcome{next: s} }

var (
	keep        = outcome{}
	backToPrior = outcome{restore: true, unpin: true}

	// unclaimed withdraws a claim from a task that is being worked on: nobody
	// holds it and it is startable again. It names Ready outright rather than
	// restoring the status the claim was taken from, because the fold carries
	// one level of undo and the status before a claim is one the definition's
	// half would have to be re-asked for anyway (Board.Status re-asks Ready).
	//
	// Work that has merged is taken up to be accepted, and giving that up leaves
	// it what it was: Shipped, which somebody has yet to accept, and not Ready,
	// which says that there is work to do. The shipment is what is asked and not
	// the status before the claim, since an acceptance and its withdrawal may
	// have come in between.
	unclaimed = outcome{next: StatusReady, merged: StatusShipped, unclaim: true}

	// letGo withdraws a claim without moving the status, which is what giving
	// up a claim on work that merged under it means. The task is still
	// merged and still unaccepted; what it no longer has is somebody holding
	// it. The earlier design folded this to Ready and said so as a known
	// defect -- a merged task reading as startable -- which a kind of its own
	// for giving up a claim is what fixes.
	letGo = outcome{unclaim: true}

	// offTheBoard removes a task, whatever it met. The remove verb refuses one
	// that somebody holds, that has merged or that is accepted, and the fold is
	// not the gate: a log that holds such a removal says the task was removed,
	// and a status that disagreed would count work the log says is off the
	// board.
	//
	// It leaves no claimant and no pin. A restore puts the task back where its
	// definition says, which is a task nobody holds and nobody has judged, so a
	// claim or a pin kept through the removal would come back as an account of
	// work that status denies. The events that made them stay in the log.
	offTheBoard = outcome{next: StatusRemoved, unclaim: true, unpin: true}
)

// transitions is the status half of the fold: every status, including the zero
// one, against every kind the log holds. The pairs that look impossible are
// written out with the rest, because a pair with no rule is a pair answered by
// default, and "keep the status" is the default that let a merged, unaccepted
// task read as live work in the records this tool replaces.
//
// The completeness of this table is checked at init.
var transitions = map[pair]outcome{
	// A task no Added event ever defined. Its events are kept and their facts
	// recorded, but no status is reported: one here would be a definition this
	// package invented. Only being added gives such a task a status.
	{statusUnadded, Added}:        to(StatusDraft),
	{statusUnadded, Depended}:     keep,
	{statusUnadded, Undepended}:   keep,
	{statusUnadded, Conflicted}:   keep,
	{statusUnadded, Unconflicted}: keep,
	{statusUnadded, Prioritized}:  keep,
	{statusUnadded, CriteriaSet}:  keep,
	{statusUnadded, Tagged}:       keep,
	{statusUnadded, Untagged}:     keep,
	{statusUnadded, Started}:      keep,
	{statusUnadded, Stopped}:      keep,
	{statusUnadded, Recorded}:     keep,
	{statusUnadded, Closed}:       keep,
	{statusUnadded, Shipped}:      keep,
	{statusUnadded, Retracted}:    keep,
	{statusUnadded, Forced}:       keep,
	{statusUnadded, Removed}:      keep,
	{statusUnadded, Restored}:     keep,

	// Added, and whether anybody has written down what finishing it means is
	// the definition's half of the question rather than the log's order.
	{StatusDraft, Added}:        keep, // a second definition says nothing new about where the task stands
	{StatusDraft, Depended}:     keep,
	{StatusDraft, Undepended}:   keep,
	{StatusDraft, Conflicted}:   keep,
	{StatusDraft, Unconflicted}: keep,
	{StatusDraft, Prioritized}:  keep,
	{StatusDraft, CriteriaSet}:  keep,
	{StatusDraft, Tagged}:       keep,
	{StatusDraft, Untagged}:     keep,
	{StatusDraft, Started}:      to(StatusInProgress),
	{StatusDraft, Stopped}:      keep, // no claim to give up
	{StatusDraft, Recorded}:     keep,
	{StatusDraft, Closed}:       to(StatusDone),
	{StatusDraft, Shipped}:      to(StatusShipped),
	{StatusDraft, Retracted}:    keep, // no judgment to withdraw
	{StatusDraft, Forced}:       keep,
	{StatusDraft, Removed}:      offTheBoard,
	{StatusDraft, Restored}:     keep, // no removal to undo, here and under every status but removed

	// Held by another task. The status fold does not put a task here (see
	// StatusBlocked); these rows answer for a board that reports it.
	{StatusBlocked, Added}:        keep,
	{StatusBlocked, Depended}:     keep,
	{StatusBlocked, Undepended}:   keep,
	{StatusBlocked, Conflicted}:   keep,
	{StatusBlocked, Unconflicted}: keep,
	{StatusBlocked, Prioritized}:  keep,
	{StatusBlocked, CriteriaSet}:  keep,
	{StatusBlocked, Tagged}:       keep,
	{StatusBlocked, Untagged}:     keep,
	// The start gate refuses a blocked task. The fold is not the gate and does
	// not re-judge what the log says happened.
	{StatusBlocked, Started}:   to(StatusInProgress),
	{StatusBlocked, Stopped}:   keep,
	{StatusBlocked, Recorded}:  keep,
	{StatusBlocked, Closed}:    to(StatusDone),
	{StatusBlocked, Shipped}:   to(StatusShipped),
	{StatusBlocked, Retracted}: keep,
	{StatusBlocked, Forced}:    keep,
	{StatusBlocked, Removed}:   offTheBoard,
	{StatusBlocked, Restored}:  keep,

	// Startable and unclaimed.
	{StatusReady, Added}:        keep,
	{StatusReady, Depended}:     keep,
	{StatusReady, Undepended}:   keep,
	{StatusReady, Conflicted}:   keep,
	{StatusReady, Unconflicted}: keep,
	{StatusReady, Prioritized}:  keep,
	{StatusReady, CriteriaSet}:  keep,
	{StatusReady, Tagged}:       keep,
	{StatusReady, Untagged}:     keep,
	{StatusReady, Started}:      to(StatusInProgress),
	{StatusReady, Stopped}:      keep,
	{StatusReady, Recorded}:     keep,
	{StatusReady, Closed}:       to(StatusDone),
	{StatusReady, Shipped}:      to(StatusShipped),
	{StatusReady, Retracted}:    keep,
	{StatusReady, Forced}:       keep,
	{StatusReady, Removed}:      offTheBoard,
	{StatusReady, Restored}:     keep,

	// Being worked on.
	{StatusInProgress, Added}:        keep,
	{StatusInProgress, Depended}:     keep,
	{StatusInProgress, Undepended}:   keep,
	{StatusInProgress, Conflicted}:   keep,
	{StatusInProgress, Unconflicted}: keep,
	{StatusInProgress, Prioritized}:  keep,
	{StatusInProgress, CriteriaSet}:  keep,
	{StatusInProgress, Tagged}:       keep,
	{StatusInProgress, Untagged}:     keep,
	{StatusInProgress, Started}:      to(StatusInProgress), // the later start holds it, because the log's order decides
	// Giving up a claim. Without this row a claim could never be given up, and
	// an implementer dying mid-task -- routine here -- would leave the task in
	// progress for ever, reachable only through a force.
	{StatusInProgress, Stopped}:   unclaimed,
	{StatusInProgress, Recorded}:  keep, // a result answered; the work goes on
	{StatusInProgress, Closed}:    to(StatusDone),
	{StatusInProgress, Shipped}:   to(StatusShipped),
	{StatusInProgress, Retracted}: keep, // the claim is not a judgment to withdraw: giving it up is Stopped
	{StatusInProgress, Forced}:    keep,
	{StatusInProgress, Removed}:   offTheBoard,
	{StatusInProgress, Restored}:  keep,

	// Merged, and nobody has accepted it.
	{StatusShipped, Added}:        keep,
	{StatusShipped, Depended}:     keep,
	{StatusShipped, Undepended}:   keep,
	{StatusShipped, Conflicted}:   keep,
	{StatusShipped, Unconflicted}: keep,
	{StatusShipped, Prioritized}:  keep,
	{StatusShipped, CriteriaSet}:  keep,
	{StatusShipped, Tagged}:       keep,
	{StatusShipped, Untagged}:     keep,
	// The acceptance path, and it is legal: accepting a merged task starts by
	// taking it up, which is how a task somebody else shipped gets accepted.
	{StatusShipped, Started}: to(StatusInProgress),
	{StatusShipped, Stopped}: letGo,
	// A task spans as many pull requests as it takes, so a second merge is
	// ordinary and leaves the task where it is.
	{StatusShipped, Recorded}:  keep,
	{StatusShipped, Closed}:    to(StatusDone),
	{StatusShipped, Shipped}:   to(StatusShipped),
	{StatusShipped, Retracted}: keep,
	{StatusShipped, Forced}:    keep,
	{StatusShipped, Removed}:   offTheBoard,
	{StatusShipped, Restored}:  keep,

	// Accepted. Only a withdrawal and a removal take a task out of done: a
	// status an ordinary event could leave would make acceptance reversible with
	// nothing in the log saying it had been reversed.
	{StatusDone, Added}:        keep,
	{StatusDone, Depended}:     keep,
	{StatusDone, Undepended}:   keep,
	{StatusDone, Conflicted}:   keep,
	{StatusDone, Unconflicted}: keep,
	{StatusDone, Prioritized}:  keep,
	{StatusDone, CriteriaSet}:  keep,
	{StatusDone, Tagged}:       keep,
	{StatusDone, Untagged}:     keep,
	// The gates refuse a start, a record and a close of a done task, so those
	// rows answer for a log an older binary wrote: a start changes the claimant
	// and not the judgment, a record changes an answer and not the judgment, and
	// a second judgment supersedes and pins its own criteria.
	{StatusDone, Started}:   keep,
	{StatusDone, Stopped}:   keep,
	{StatusDone, Recorded}:  keep,
	{StatusDone, Closed}:    to(StatusDone),
	{StatusDone, Shipped}:   keep, // a follow-up pull request merging after acceptance
	{StatusDone, Retracted}: backToPrior,
	{StatusDone, Forced}:    keep,
	{StatusDone, Removed}:   offTheBoard,
	{StatusDone, Restored}:  keep,

	// Taken off the board. The definition goes on being written, what a task is
	// not depending on where it stands, and nothing but a restore moves the
	// status. The gates refuse a start, a record and a close here and sync
	// records no shipment, so those rows answer for a log something else wrote:
	// a start and a close leave no claim and no pin, for offTheBoard's reason.
	{StatusRemoved, Added}:        keep,
	{StatusRemoved, Depended}:     keep,
	{StatusRemoved, Undepended}:   keep,
	{StatusRemoved, Conflicted}:   keep,
	{StatusRemoved, Unconflicted}: keep,
	{StatusRemoved, Prioritized}:  keep,
	{StatusRemoved, CriteriaSet}:  keep,
	{StatusRemoved, Tagged}:       keep,
	{StatusRemoved, Untagged}:     keep,
	{StatusRemoved, Started}:      offTheBoard,
	{StatusRemoved, Stopped}:      keep,
	{StatusRemoved, Recorded}:     keep,
	{StatusRemoved, Closed}:       offTheBoard,
	{StatusRemoved, Shipped}:      keep,
	{StatusRemoved, Retracted}:    keep,
	{StatusRemoved, Forced}:       keep,
	{StatusRemoved, Removed}:      keep,
	// Draft is the fold's word for "ask the definition", which Board.Status
	// does: the task comes back a draft, blocked or ready.
	{StatusRemoved, Restored}: to(StatusDraft),
}

// statuses is the whole domain of the status table's first key.
var statuses = []Status{
	statusUnadded, StatusDraft, StatusBlocked, StatusReady,
	StatusInProgress, StatusShipped, StatusDone, StatusRemoved,
}

// kinds is the whole domain of both tables' kind key. event.go's constant
// block is the source; a kind added there and left out here still cannot be
// folded quietly, because Fold panics on a combination with no rule.
var kinds = []EventKind{
	Added, Depended, Undepended, CriteriaSet, Tagged, Untagged,
	Started, Stopped, Recorded, Closed, Shipped, Retracted, Forced,
	Removed, Restored, Conflicted, Unconflicted, Prioritized,
}

// Both tables are checked the moment the package loads, rather than whenever a
// log happens to reach a hole in one. A hand-written table of more than a
// hundred rows is exactly the place a pair goes missing, and the fold's contract
// is that no combination is left to a default.
func init() {
	for _, status := range statuses {
		for _, kind := range kinds {
			if _, ok := transitions[pair{status, kind}]; !ok {
				panic(fmt.Sprintf("task: the fold's status table has no rule for status %q meeting event kind %q", status, kind))
			}
		}
	}
	if want := len(statuses) * len(kinds); len(transitions) != want {
		panic(fmt.Sprintf("task: the fold's status table holds %d rules for %d pairs, so one of them names a status or a kind that does not exist",
			len(transitions), want))
	}
	for _, kind := range kinds {
		if _, ok := definitions[kind]; !ok {
			panic(fmt.Sprintf("task: the fold's definition table has no rule for event kind %q", kind))
		}
	}
	for kind := range definitions {
		if !slices.Contains(kinds, kind) {
			panic(fmt.Sprintf("task: the fold's definition table has a rule for %q, which is not a kind the log holds", kind))
		}
	}
}
