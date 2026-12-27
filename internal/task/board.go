package task

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Board is everything the log says: every task's definition and where it
// stands, folded from one read of one stream.
//
// It is the whole of what a gate decides against. The definitions used to come
// from a repository's plan files at a pinned ref, and the state from the log,
// which meant two reads that could describe two different worlds and a set of
// rules that could be edited outside the gate that checked them. One fold of
// one log answers both.
//
// A Board is read-only once folded. Every accessor hands back a copy of
// anything a caller could otherwise write through, so that nothing downstream
// can edit the board's own record of a task.
type Board struct {
	// tasks is one entry per task the log holds any event for, keyed by the
	// id's comparison form (NormalizeID). A task with events and no definition
	// is in here too: losing state quietly is the failure this design refuses
	// everywhere.
	tasks map[string]*folding

	// waived is the conflicts an override covers while both of the tasks are in
	// progress (fold.go, waivers).
	waived map[conflict]struct{}
}

// IDs is every task the log holds, in the spelling it was defined under and in
// order.
//
// The order is the comparison form's, so that `T-9` and `t-10` sort the way a
// reader expects rather than by where upper case falls in ASCII, and two
// readings of one log agree about it.
func (b Board) IDs() []string {
	keys := slices.Sorted(maps.Keys(b.tasks))
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, b.tasks[key].def.ID)
	}
	return out
}

// OnBoard is IDs without the removed tasks: what there is to do, to report on
// and to draw.
func (b Board) OnBoard() []string {
	return slices.DeleteFunc(b.IDs(), func(id string) bool { return b.Status(id) == StatusRemoved })
}

// Removed is the tasks taken off the board, in IDs' order.
func (b Board) Removed() []string {
	return slices.DeleteFunc(b.IDs(), func(id string) bool { return b.Status(id) != StatusRemoved })
}

// Has reports whether the log holds any event for the task, defined or not.
func (b Board) Has(id string) bool {
	_, held := b.tasks[NormalizeID(id)]
	return held
}

// Declares reports whether an Added event defined the task, which is what
// makes it a task the board holds rather than an id somebody's event named.
//
// It is what a dependency must satisfy: a dependency names a task that is
// defined, and anything else is an error (design, "add, depend, undepend,
// criteria and tag write what a task is").
func (b Board) Declares(id string) bool {
	f, held := b.tasks[NormalizeID(id)]
	return held && f.declared
}

// Def is the task's definition as the log folded it, and whether an Added
// event defined it.
//
// The definition comes back for an undefined task too, carrying whatever its
// events said, because an event naming a task nothing defined is state the
// board keeps rather than drops. What says it was never defined is the second
// return, and Board.Status reports no status for it.
func (b Board) Def(id string) (Def, bool) {
	f, held := b.tasks[NormalizeID(id)]
	if !held {
		return Def{}, false
	}
	return f.def.clone(), f.declared
}

// Spelling is the id as the board holds it: the spelling the task was defined
// under, whatever case it was asked about in.
//
// It is what every rendering echoes back, and the design says so outright --
// "the defined spelling is what is echoed back". A board holds one task under
// one spelling, and a rendering that echoed the query instead is how a reader
// comes to believe there are two, which is the whole of what the case rule
// exists to prevent. In a document a program parses that is not cosmetic: an id
// that does not match the board's, handed to anything keyed on ids, is a second
// apparent task.
//
// An id the log holds nothing whatever for has no spelling of its own and comes
// back as it was asked, because the alternative is an answer with no subject.
func (b Board) Spelling(id string) string {
	f, held := b.tasks[NormalizeID(id)]
	if !held || f.def.ID == "" {
		return id
	}
	return f.def.ID
}

// State is where the log says the task stands. A task the log holds nothing
// for is the zero State, whose zero Status says no definition added it.
func (b Board) State(id string) State {
	f, held := b.tasks[NormalizeID(id)]
	if !held {
		return State{}
	}
	state := f.state
	state.ForcedOver = slices.Clone(f.state.ForcedOver)
	return state
}

// Status is the status to report for a task: the fold's, refined by the half
// of the question the log's order cannot answer.
//
// It is a lookup. Every status is decided when the board is folded (resolve),
// because deciding one here would mean asking each dependency for its status,
// which asks each of ITS dependencies -- and a log holding a cycle would then
// recurse until the stack ran out, on a board pitmaster was asked to render.
// A write refuses a cycle, and a write-time check protects no reader: the log
// is a branch, so an event every verb would have refused can still be pushed
// to it, and a foreign commit's events are rendered rather than dropped.
//
// The status fold leaves a defined task at Draft because the order of the
// events says nothing about whether its dependencies are done, whether a task it
// conflicts with is in progress, or whether anybody wrote down what finishing it
// means. All of it is known once every event is folded, so Blocked and Ready are
// decided here. Nothing past the start gate moves: a started, merged or accepted
// task is work the log says happened, and neither a dependency nor a conflict is
// a reason to relabel it.
//
// A task the fold left at Ready is re-asked along with the drafts. The fold
// writes Ready for one event, a claim given up, and all that event says is
// that nobody holds the task; a dependency may have been added behind the
// claim, or the criteria it was started against may be gone.
//
// Draft is the floor and Ready is never an answer by default. The order of the
// questions is the design's: a task with no criteria is a draft whatever its
// dependencies say, because `draft` means nobody has written down what
// finished looks like, which is a different thing to report than `blocked`.
func (b Board) Status(id string) Status {
	f, held := b.tasks[NormalizeID(id)]
	if !held {
		return statusUnadded
	}
	return f.status
}

// Unresolved lists the dependencies of a task that are not yet satisfied, in
// the order the definition holds them and once each.
//
// A dependency is satisfied when the task it names is done, and by nothing
// else. An earlier design let an edge open when the other task's work merged;
// measured, 21 of 446 dependencies asked for that and every one of those
// parents has since been accepted, so the dimension bought a field on every
// edge to express a case that never arose.
//
// A dependency naming a task the board does not declare is unresolved,
// whatever the log says about that id. That is the fail-safe direction: the
// definition is what says what accepting the prerequisite meant, so resolving
// an id on a status alone would let a mistyped edge be satisfied by a
// coincidence of naming. A dependency in a loop with this task is unresolved
// for the same reason, and for ever (resolve).
func (b Board) Unresolved(id string) []string {
	f, held := b.tasks[NormalizeID(id)]
	if !held {
		return nil
	}
	return slices.Clone(f.unresolved)
}

// Cyclic reports that the task waits, directly or through other tasks, on
// something that waits on it.
//
// Every task in such a loop is held at Blocked and none of them can ever be
// started, so it is reported rather than left as a board whose tasks are all
// blocked with nothing saying why. Loop names the tasks in it.
func (b Board) Cyclic(id string) bool {
	f, held := b.tasks[NormalizeID(id)]
	return held && f.cyclic
}

// Loop is the dependency loop a cyclic task sits in, in order, with the first
// task repeated at the end. It is empty for a task that is in none.
func (b Board) Loop(id string) []string {
	if !b.Cyclic(id) {
		return nil
	}
	return loopFrom(b.tasks[NormalizeID(id)].def.ID, b.successors)
}

// Cycles is every task that sits in a dependency loop, in order.
func (b Board) Cycles() []string {
	var out []string
	for _, id := range b.IDs() {
		if b.Cyclic(id) {
			out = append(out, id)
		}
	}
	return out
}

// successors are the tasks one task's dependencies name, in order and only
// those the board holds a definition for. An edge to an id nothing declares is
// unresolved and named by a refusal of its own; it cannot be part of a loop
// either, having no edges to come back along. An edge to a removed task is left
// out for the walk that decided who sits in a loop: resolve reads the status of
// such a task and never its edges.
func (b Board) successors(id string) []string {
	f, held := b.tasks[NormalizeID(id)]
	if !held {
		return nil
	}
	var out []string
	for _, on := range f.def.Dependencies {
		if b.Declares(on) && b.Status(on) != StatusRemoved {
			out = append(out, on)
		}
	}
	return out
}

// resolve decides every task's status and what holds it, once, when the board
// is folded.
//
// The walk is depth-first with the path it is on marked, and a dependency met
// again on that path counts as NOT done -- which holds every task in the loop
// at Blocked. That is the fail-safe direction the design names: the cost of
// holding a task that was startable is a question somebody answers, and the
// cost of releasing one that was not is the failure this design exists to
// prevent.
//
// Each task's status is decided once and read thereafter, so a chain of a
// thousand dependencies costs one walk rather than one per task: asking the
// question again per task is exponential on a deep board, which is its own way
// of taking the tool down.
func (b Board) resolve() {
	const (
		unseen = iota
		onPath
		walked
	)
	mark := make(map[string]int, len(b.tasks))
	var path []string

	var refine func(key string) Status
	refine = func(key string) Status {
		f, held := b.tasks[key]
		if !held {
			// An id nothing declares. It is never done, which is what holds
			// the task that named it.
			return statusUnadded
		}
		switch mark[key] {
		case walked:
			return f.status
		case onPath:
			// The loop. Answering anything but Done here is what keeps the
			// walk finite, and Blocked is what is true of every task in it --
			// every one, which is why the whole of the path from here back is
			// marked rather than the one task the loop closed onto.
			for _, held := range path[slices.Index(path, key):] {
				b.tasks[held].cyclic = true
			}
			return StatusBlocked
		}
		mark[key] = onPath
		path = append(path, key)

		switch status := f.state.Status; {
		case status != StatusDraft && status != StatusReady:
			f.status = status
		case !f.declared || len(f.def.Criteria) == 0:
			f.status = StatusDraft
		default:
			f.status = StatusReady
			for _, on := range f.def.Dependencies {
				if refine(NormalizeID(on)) != StatusDone {
					f.status = StatusBlocked
				}
			}
			// The fold's own status answers this one, so a conflict sends the
			// walk nowhere and two tasks that conflict are not a loop.
			if len(b.HeldByConflict(key)) > 0 {
				f.status = StatusBlocked
			}
		}
		mark[key] = walked
		path = path[:len(path)-1]
		return f.status
	}

	for _, key := range slices.Sorted(maps.Keys(b.tasks)) {
		refine(key)
	}
	// What holds each task, now that every status is known. It is answered for
	// every task and not only a blocked one: a task somebody started behind a
	// dependency that is not done is what the pull-request check reports, and
	// this is where that question is settled once.
	for _, f := range b.tasks {
		for _, on := range f.def.Dependencies {
			if b.Status(on) != StatusDone {
				f.unresolved = append(f.unresolved, on)
			}
		}
	}
}

// Answer is the latest result recorded for one of a task's criteria, and
// whether it covers the criterion at the acceptance gate. A result recorded
// before the task's latest retraction does not, unless an acceptance since rests
// on it, and none is returned for one that does not: Outdated is what tells that
// criterion from one nothing ever answered.
//
// The latest is the answer the gate reads. An earlier one is not replaced in
// the log -- a criterion that failed on Monday and passed on Wednesday is a
// true account of what happened -- and what the fold keeps is which answer is
// current.
func (b Board) Answer(id, criterion string) (Result, bool) {
	f, held := b.tasks[NormalizeID(id)]
	if !held {
		return Result{}, false
	}
	latest, recorded := f.answers[criterion]
	if !recorded || latest.outdated {
		return Result{}, false
	}
	return latest.result, true
}

// Outdated reports that the latest result recorded for a criterion is from
// before the task's latest retraction and that no acceptance has rested on it
// since, so that the criterion is unanswered though the log holds an answer to
// it.
func (b Board) Outdated(id, criterion string) bool {
	f, held := b.tasks[NormalizeID(id)]
	return held && f.answers[criterion].outdated
}

// Contending lists the tasks this one conflicts with that are in progress, in
// the order the conflicts were declared.
//
// In progress is the whole of the predicate. A conflict says that two tasks
// change the same code and may not do it at once, so it holds while somebody is
// changing it: work that merged or was accepted holds nothing, nor does a claim
// given up, and a retracted task that is back in progress holds again.
func (b Board) Contending(id string) []string {
	f, held := b.tasks[NormalizeID(id)]
	if !held {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(f.def.Conflicts), func(with string) bool {
		return b.State(with).Status != StatusInProgress
	})
}

// HeldByConflict lists the tasks a conflict makes this one wait for before it can
// be started: the ones Contending names, and none where its own work has merged. A
// start of merged work takes it over to accept it, and that is not two people in
// the same code, what this one changed having landed.
//
// Merged is asked of the shipments in the log, as Remove asks it, and not of the
// status, which later events move off StatusShipped while the merge stays true.
func (b Board) HeldByConflict(id string) []string {
	if b.State(id).Merged {
		return nil
	}
	return b.Contending(id)
}

// Beside lists the tasks in progress together with this one that it conflicts
// with. It is empty for a task that is not in progress itself, which such a task
// holds rather than overlaps (Contending).
func (b Board) Beside(id string) []string {
	if b.State(id).Status != StatusInProgress {
		return nil
	}
	return b.Contending(id)
}

// waives reports whether an override covers the present overlap of two tasks
// that conflict.
func (b Board) waives(id, with string) bool {
	_, waived := b.waived[conflictOf(id, with)]
	return waived
}

// restoresTo is the status that withdrawing a done task's judgment puts it back
// in, which is the fold's one level of undo (fold.go, backToPrior).
func (b Board) restoresTo(id string) Status {
	f, held := b.tasks[NormalizeID(id)]
	if !held {
		return statusUnadded
	}
	return f.prior
}

// Dependents lists every task that declares a dependency on id, in order. A
// task is named once however many times it declares the edge.
func (b Board) Dependents(id string) []string {
	var out []string
	for _, dependent := range b.IDs() {
		if b.tasks[NormalizeID(dependent)].def.DependsOn(id) {
			out = append(out, dependent)
		}
	}
	return out
}

// ErrRejected reports a change the board will not take: a malformed
// definition, a duplicate id, a dependency on a task nothing declares, a
// cycle, evidence naming a criterion that does not exist.
//
// It is a sentinel rather than a plain error so that the exit-code contract
// can tell the three apart: this is the call being malformed, ErrRefused is a
// gate saying no, and anything else is pitmaster failing to carry the call
// out. A refusal and a crash must not look alike to a script.
var ErrRejected = errors.New("the board will not take that")

// Rejection is ErrRejected with the event it is about. The board's sentence
// names a task, and what a reader of a file of forty has to find is an entry, so
// the caller that turned entries into events is told which event it was.
type Rejection struct {
	// At is the event's index in the batch that was judged.
	At int

	// Err is what is wrong with it.
	Err error
}

func (r *Rejection) Error() string { return ErrRejected.Error() + ": " + r.Err.Error() }

// Unwrap is both halves, so that a Rejection is an ErrRejected.
func (r *Rejection) Unwrap() []error { return []error{ErrRejected, r.Err} }

// Validate refuses a batch of events the board cannot take, naming what is
// wrong with the first one that is.
//
// It is what every writing verb asks before it appends, and it is the whole of
// what the design means by "each refuses what it cannot accept": a dependency
// on a task no definition declares, a cycle, a duplicate id, a criterion on a
// task that does not exist.
//
// The batch is judged as a whole: each event in order, against the board each
// earlier one would have produced, and the edges and the conflicts its new tasks
// declare against the board all of it would leave. So a task of an `add -f` file
// may depend on or conflict with any other task of the file, whichever is listed
// first, and the graph is asked for a loop once every edge is in it: one closed
// inside the file is reported as the loop it is, and not as an id nothing
// declares. It is also what makes "validated whole and written whole" mean
// something: a defect on the three-hundredth line leaves nothing written, rather
// than two hundred and ninety-nine tasks and no way to tell which.
//
// What it does not judge is where a task stands. Whether a task may be started
// or accepted is the gates' question, asked at the moment of the act and
// answered with a named refusal an override can quote; this answers with an
// error, because a malformed input is not something an override should be able
// to wave through.
func (b Board) Validate(events []Event) error {
	w := b.working()
	var early []int
	for i := range events {
		if events[i].Kind == Conflicted && addedIn(events[i+1:], events[i].Task) {
			early = append(early, i)
			continue
		}
		w.at = i
		if err := w.admit(&events[i]); err != nil {
			return &Rejection{At: i, Err: err}
		}
	}
	for _, i := range early {
		if err := w.admit(&events[i]); err != nil {
			return &Rejection{At: i, Err: err}
		}
	}
	for _, edge := range w.edges {
		if err := w.declared(edge.id, edge.on); err != nil {
			return &Rejection{At: edge.at, Err: err}
		}
	}
	if err := w.cycles(); err != nil {
		return fmt.Errorf("%w: %w", ErrRejected, err)
	}
	return nil
}

// addedIn reports whether one of these events adds the task. A conflict event with
// that behind it in its batch is a new task's own (AddEvents), and is judged once
// the batch has been: a task whose id is taken is refused as that, and not over a
// conflict of the one that has the id.
func addedIn(events []Event, id string) bool {
	for i := range events {
		if events[i].Kind == Added && SameID(events[i].Task, id) {
			return true
		}
	}
	return false
}

// working is the board's definitions as a batch of events would leave them: a
// scratch copy, so that validating a batch cannot change the board it was
// judged against.
func (b Board) working() *working {
	w := &working{
		defs:     make(map[string]Def, len(b.tasks)),
		accepted: make(map[string]bool, len(b.tasks)),
		removed:  make(map[string]bool),
	}
	for key, f := range b.tasks {
		if !f.declared {
			continue
		}
		w.defs[key] = f.def.clone()
		w.accepted[key] = f.status == StatusDone
		w.removed[key] = f.status == StatusRemoved
	}
	return w
}

// working is the definitions a batch of events is judged against, as the batch
// would leave them.
type working struct {
	defs map[string]Def

	// accepted is the tasks whose acceptance stands, and removed the tasks
	// taken off the board. They are the two pieces of status a definition rule
	// reads: criteria may not change under a judgment already made against them,
	// and no edge may be declared onto a task nobody is going to do.
	accepted map[string]bool
	removed  map[string]bool

	// touched is every task an event in the batch changed the edges of, which
	// is where a cycle could have been closed.
	touched []string

	// at is the event being judged, and edges every dependency an Added event
	// declared, which are asked about once the whole batch is in (Validate).
	at    int
	edges []addedEdge
}

// addedEdge is a dependency a new task was added with, and the event that
// declared it.
type addedEdge struct {
	at     int
	id, on string
}

// admit judges one event of the batch and applies it to the scratch copy.
//
// Every kind is named. The ones the gates own fall through with nothing to
// say here, and a kind nobody has answered for panics rather than being
// admitted by default -- as in the fold, and for the same reason: the kinds
// are frozen, so an unanswered one is a defect in this package.
func (w *working) admit(e *Event) error {
	switch e.Kind {
	case Added:
		return w.add(e)
	case Depended:
		return w.depend(e)
	case Undepended:
		return w.undepend(e)
	case Conflicted:
		return w.conflict(e)
	case Unconflicted:
		return w.unconflict(e)
	case CriteriaSet:
		return w.setCriteria(e)
	case Tagged:
		return w.tag(e)
	case Untagged:
		return w.untag(e)
	case Prioritized:
		_, err := w.defined(e)
		return err
	case Recorded, Closed:
		return w.results(e)
	case Removed, Restored:
		def, err := w.defined(e)
		if err != nil {
			return err
		}
		w.removed[NormalizeID(def.ID)] = e.Kind == Removed
		return nil
	case Started, Stopped, Shipped, Retracted, Forced:
		// Where a task stands is the gates' question. Nothing about one of
		// these is a statement about what a task is.
		return nil
	default:
		panic(fmt.Sprintf("task: nothing says whether the board may take an event of kind %q", e.Kind))
	}
}

// add takes a whole definition, which is what `add` writes.
func (w *working) add(e *Event) error {
	def := Def{
		ID:           e.Task,
		Title:        e.Title,
		Tags:         tagMap(e.Tags),
		Dependencies: dependencyList(e.Dependencies),
		Criteria:     slices.Clone(e.Criteria),
	}
	if err := ValidateDef(def); err != nil {
		return err
	}
	if held, taken := w.defs[NormalizeID(def.ID)]; taken {
		if w.removed[NormalizeID(def.ID)] {
			return fmt.Errorf("the board already holds %s, which was removed, so adding %s would be a second task with one id: %s",
				held.ID, def.ID, putBack)
		}
		// Case-insensitively: `t-9` and `T-9` are one task, and a board may not
		// hold both. The spelling already on the board is named, because the
		// difference between the two is the whole of what somebody has to see.
		return fmt.Errorf("the board already holds %s, so adding %s would be a second task with one id: an update is depend, conflict, criteria or tag",
			held.ID, def.ID)
	}
	for _, on := range def.Dependencies {
		w.edges = append(w.edges, addedEdge{at: w.at, id: def.ID, on: on})
	}
	w.defs[NormalizeID(def.ID)] = def
	w.touch(def.ID)
	return nil
}

// depend adds dependencies to a task that already exists.
func (w *working) depend(e *Event) error {
	def, err := w.defined(e)
	if err != nil {
		return err
	}
	if len(e.Dependencies) == 0 {
		return fmt.Errorf("a dependency event for %s names no task to depend on", def.ID)
	}
	for _, on := range e.Dependencies {
		if err := ValidID(on); err != nil {
			return fmt.Errorf("%s cannot depend on an id that is not a task id: %w", def.ID, err)
		}
		if SameID(on, def.ID) {
			return fmt.Errorf("%s cannot depend on itself", def.ID)
		}
		if err := w.declared(def.ID, on); err != nil {
			return err
		}
		if def.DependsOn(on) {
			return fmt.Errorf("%s already depends on %s", def.ID, on)
		}
		def.Dependencies = append(def.Dependencies, on)
	}
	w.defs[NormalizeID(def.ID)] = def
	w.touch(def.ID)
	return nil
}

// undepend removes dependencies from a task.
//
// Removing one the task does not hold is an error, and that is the one rule
// here worth stating out loud. The fold applies such an event as a no-op, the
// fold being total and unable to refuse anything, so nothing downstream would
// ever report it: an event that changes nothing is a mistyped id nearly every
// time, and the place to say so is before it is written.
func (w *working) undepend(e *Event) error {
	def, err := w.defined(e)
	if err != nil {
		return err
	}
	if len(e.Dependencies) == 0 {
		return fmt.Errorf("an undepend event for %s names no dependency to remove", def.ID)
	}
	for _, on := range e.Dependencies {
		if !def.DependsOn(on) {
			return fmt.Errorf("%s does not depend on %s, so there is nothing to remove; it depends on %s",
				def.ID, on, dependencyNames(def.Dependencies))
		}
		def.Dependencies = slices.DeleteFunc(def.Dependencies, func(held string) bool { return SameID(held, on) })
	}
	w.defs[NormalizeID(def.ID)] = def
	// Removing an edge cannot close a loop, so this is not touched: a cycle
	// walk over it would re-report a loop the batch did not create.
	return nil
}

// conflict declares that a task and each one the event names may not be in
// progress together, on both definitions, so that the next event of the batch
// finds it from either end.
//
// Whichever task is named first, the answer is the same, so a removed task is
// refused at both ends where depend refuses it only as the one waited on. It is
// not touched for the cycle walk: neither task waits for the other, so a
// conflict closes no loop.
func (w *working) conflict(e *Event) error {
	def, err := w.defined(e)
	if err != nil {
		return err
	}
	if len(e.Conflicts) == 0 {
		return fmt.Errorf("a conflict event for %s names no task to conflict with", def.ID)
	}
	for _, with := range e.Conflicts {
		if err := ValidID(with); err != nil {
			return fmt.Errorf("%s cannot conflict with an id that is not a task id: %w", def.ID, err)
		}
		if SameID(with, def.ID) {
			return fmt.Errorf("%s cannot conflict with itself", def.ID)
		}
		other, declared := w.defs[NormalizeID(with)]
		if !declared {
			return fmt.Errorf("%s would conflict with %s, which no definition declares: a conflict names a task the board holds",
				def.ID, with)
		}
		for _, end := range []string{def.ID, other.ID} {
			if w.removed[NormalizeID(end)] {
				return fmt.Errorf("%s and %s cannot conflict, because %s was removed and nobody will work on it: %s",
					def.ID, other.ID, end, putBack)
			}
		}
		if def.ConflictsWith(with) {
			return fmt.Errorf("%s already conflicts with %s, and a conflict is declared once for both", def.ID, other.ID)
		}
		def.Conflicts = append(def.Conflicts, other.ID)
		other.Conflicts = append(other.Conflicts, def.ID)
		w.defs[NormalizeID(def.ID)] = def
		w.defs[NormalizeID(other.ID)] = other
	}
	return nil
}

// unconflict drops conflicts, from whichever end the event names. One the two do
// not have is an error, for undepend's reason.
func (w *working) unconflict(e *Event) error {
	def, err := w.defined(e)
	if err != nil {
		return err
	}
	if len(e.Conflicts) == 0 {
		return fmt.Errorf("an unconflict event for %s names no conflict to drop", def.ID)
	}
	for _, with := range e.Conflicts {
		if !def.ConflictsWith(with) {
			return fmt.Errorf("%s does not conflict with %s, so there is nothing to drop; it conflicts with %s",
				def.ID, with, dependencyNames(def.Conflicts))
		}
		def.Conflicts = without(def.Conflicts, with)
		w.defs[NormalizeID(def.ID)] = def
		if other, declared := w.defs[NormalizeID(with)]; declared {
			other.Conflicts = without(other.Conflicts, def.ID)
			w.defs[NormalizeID(with)] = other
		}
	}
	return nil
}

// without is a list of ids with one of them gone.
func without(ids []string, gone string) []string {
	return slices.DeleteFunc(ids, func(id string) bool { return SameID(id, gone) })
}

// setCriteria replaces a task's acceptance criteria.
func (w *working) setCriteria(e *Event) error {
	def, err := w.defined(e)
	if err != nil {
		return err
	}
	if len(e.Criteria) == 0 {
		return fmt.Errorf("the acceptance criteria of %s would be emptied, and a task with none cannot be started: say what finishing it means instead",
			def.ID)
	}
	if err := validateCriteria(def.ID, e.Criteria); err != nil {
		return err
	}
	if w.accepted[NormalizeID(def.ID)] {
		// The acceptance pinned the criteria it was made against, so a rewrite
		// under it would re-interpret a judgment already made. Withdrawing the
		// judgment first is what says out loud that it no longer stands.
		return fmt.Errorf("%s is accepted, and its acceptance was pinned to the criteria it was judged against: withdraw the judgment before changing them",
			def.ID)
	}
	def.Criteria = slices.Clone(e.Criteria)
	w.defs[NormalizeID(def.ID)] = def
	return nil
}

// tag sets tags on a task.
func (w *working) tag(e *Event) error {
	def, err := w.defined(e)
	if err != nil {
		return err
	}
	if len(e.Tags) == 0 {
		return fmt.Errorf("a tag event for %s names no tag to set", def.ID)
	}
	if def.Tags == nil {
		def.Tags = make(map[string]string, len(e.Tags))
	}
	for _, t := range e.Tags {
		if err := ValidTag(t.Key, t.Value); err != nil {
			return fmt.Errorf("%s: %w", def.ID, err)
		}
		def.Tags[t.Key] = t.Value
	}
	w.defs[NormalizeID(def.ID)] = def
	return nil
}

// untag removes tag keys from a task. A key the task does not carry is an
// error, for undepend's reason.
func (w *working) untag(e *Event) error {
	def, err := w.defined(e)
	if err != nil {
		return err
	}
	if len(e.Tags) == 0 {
		return fmt.Errorf("an untag event for %s names no tag to remove", def.ID)
	}
	for _, t := range e.Tags {
		if _, carried := def.Tags[t.Key]; !carried {
			return fmt.Errorf("%s carries no tag %q, so there is nothing to remove; it carries %s",
				def.ID, t.Key, tagKeys(def.Tags))
		}
		delete(def.Tags, t.Key)
	}
	w.defs[NormalizeID(def.ID)] = def
	return nil
}

// results judges the evidence an event records against the criteria that bind.
func (w *working) results(e *Event) error {
	def, err := w.defined(e)
	if err != nil {
		return err
	}
	if len(e.Results) == 0 && e.Kind == Recorded {
		return fmt.Errorf("a record event for %s carries no result", def.ID)
	}
	return ValidateResults(def, e.Results)
}

// defined is the definition the event is about, refusing an event about a task
// no definition declares. Every verb but `add` needs one, and naming a task
// that does not exist is the ordinary typo.
//
// The sentence names the VERB somebody typed and not the event's kind. A kind
// is past tense, so interpolating it here read "so there is nothing to closed"
// and "so there is nothing to criteria_set" -- a defect in the sentence only,
// the exit code and the refusal itself having always been right (event.go,
// verbs).
func (w *working) defined(e *Event) (Def, error) {
	def, declared := w.defs[NormalizeID(e.Task)]
	if !declared {
		return Def{}, fmt.Errorf("the board holds no task %s, so there is nothing for %s to act on", e.Task, verbOf(e.Kind))
	}
	return def, nil
}

// putBack is the way back for a removed task, said wherever a call is refused
// because it names one.
const putBack = "restore is what puts it back on the board"

// declared refuses an edge to an id no definition declares, and one onto a
// removed task.
//
// Such an edge is safe in the sense that nothing is wrongly released -- an
// unresolved dependency holds its task for ever -- and that is exactly the
// problem: `BC-99` typed for `BC-9` would be accepted in silence and the task
// blocked for ever with nothing naming the id that is missing. Safe and
// undiagnosable is not a state this design settles for.
//
// An edge onto a removed task would hold its task the same way, nobody being
// about to finish what it names. Refusing it here and refusing the removal of a
// task something live depends on are the two halves of one rule: no live task
// depends on a removed one (gate.go, Remove, Restore).
func (w *working) declared(id, on string) error {
	held, ok := w.defs[NormalizeID(on)]
	if !ok {
		return fmt.Errorf("%s would depend on %s, which no definition declares: a dependency names a task the board holds",
			id, on)
	}
	if w.removed[NormalizeID(on)] {
		return fmt.Errorf("%s would depend on %s, which was removed, so nothing would ever finish it: %s",
			id, held.ID, putBack)
	}
	return nil
}

// touch records that an event added edges to a task, which is where a cycle
// could have been closed.
func (w *working) touch(id string) {
	if !slices.ContainsFunc(w.touched, func(held string) bool { return SameID(held, id) }) {
		w.touched = append(w.touched, id)
	}
}

// cycles refuses a batch that leaves a loop in the dependency graph, naming
// the loop.
//
// It is refused at write time rather than reported at query time: a cycle that
// renders as `(cycle)` in a report is a cycle that has already misled
// somebody, and the task it holds can never be started whatever anybody does
// to it afterwards.
//
// Only the tasks the batch added edges to are walked. A loop that was already
// there is not this batch's to answer for -- it cannot be, since nothing could
// then be written to the board at all -- and removing an edge cannot close
// one.
func (w *working) cycles() error {
	for _, id := range w.touched {
		if loop := loopFrom(id, w.successors); loop != nil {
			return fmt.Errorf("the dependencies would hold a cycle: %s", strings.Join(loop, cycleArrow))
		}
	}
	return nil
}

// cycleArrow joins the tasks of a reported loop, in order.
const cycleArrow = " -> "

// loopFrom walks dependencies from one task and reports the first loop that
// comes back to a task already on the path, naming every task in it in order
// with the first repeated at the end -- so that a reader can follow the loop
// without reconstructing the edge that closes it.
//
// It takes the successors as a function because two callers need one walk: the
// write-time check, which refuses an edge that closes a loop, and the fold,
// which has to survive one that was written anyway. Two cycle detectors that
// can disagree is a defect this project has met before.
//
// The walk is depth-first over the ids in order, so that one set of
// definitions yields one answer however a map hands them over.
func loopFrom(start string, successors func(id string) []string) []string {
	const (
		unseen = iota
		onPath
		walked
	)
	state := make(map[string]int, 16)
	var path []string
	var loop []string

	var walk func(id string) bool
	walk = func(id string) bool {
		key := NormalizeID(id)
		state[key] = onPath
		path = append(path, id)
		for _, on := range successors(id) {
			switch state[NormalizeID(on)] {
			case onPath:
				at := slices.IndexFunc(path, func(held string) bool { return SameID(held, on) })
				loop = append(slices.Clone(path[at:]), path[at])
				return true
			case unseen:
				if walk(on) {
					return true
				}
			}
		}
		path = path[:len(path)-1]
		state[key] = walked
		return false
	}
	walk(start)
	return loop
}

// successors are the tasks one task's dependencies name, in order and only
// those a definition declares. An edge to an id nothing declares is refused
// where it is written; one that reached the board anyway has no edges of its
// own and cannot be part of a loop.
func (w *working) successors(id string) []string {
	var out []string
	for _, on := range w.defs[NormalizeID(id)].Dependencies {
		if _, declared := w.defs[NormalizeID(on)]; declared {
			out = append(out, on)
		}
	}
	return out
}

// dependencyNames lists what a task does depend on, or conflicts with, for a
// message about a removal that names something it does not.
func dependencyNames(deps []string) string {
	if len(deps) == 0 {
		return "nothing"
	}
	return strings.Join(deps, ", ")
}

// tagKeys lists the tag keys a task carries, for the same reason.
func tagKeys(tags map[string]string) string {
	if len(tags) == 0 {
		return "none"
	}
	return strings.Join(slices.Sorted(maps.Keys(tags)), ", ")
}
