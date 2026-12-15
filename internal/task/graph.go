package task

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// FindingCycle reports a loop in the blocker graph.
//
// It lives here and not with the load's kinds in def.go because a cycle is
// not something a load can see: read one declaration at a time, every line of
// a loop is clean, and the loop exists only once every definition's edges are
// in one place.
const FindingCycle FindingKind = "cycle"

// cycleArrow joins the tasks of a reported loop, in order.
const cycleArrow = " -> "

// Graph is every definition's prerequisites, expanded and indexed for lookup,
// together with the tasks whose definitions pitmaster could not read in full.
//
// Everything a query needs is decided when the graph is built. A report that
// worked a cycle out at query time would render it as `(cycle)` to somebody
// it has already misled, and two callers computing readiness from the same
// definitions could disagree about it.
type Graph struct {
	// nodes holds one entry per task a definition declares, so membership is
	// what "has a definition" means to a query: a definition with no
	// prerequisites at all still has an entry.
	nodes map[string]node

	// incomplete is every task a finding said was not read in full. It is
	// kept apart from nodes because a finding can name a task no definition
	// declares, and a graph that dropped that one would answer "read in full"
	// for an id it knows nothing about.
	incomplete map[string]struct{}
}

// node is one task's place in the graph.
type node struct {
	// blockers are the task's prerequisites with the quantifier already
	// expanded, sorted and deduplicated, so that no answer depends on the
	// order a map handed the definitions over in.
	blockers []Blocker

	// hasCriteria is the one thing Refine needs from the definition besides
	// its edges. It is copied in at build time rather than read from a defs
	// map passed to Refine, because a second map is a second chance for the
	// answer to be about a different tree than the graph was built from.
	hasCriteria bool
}

// BuildGraph indexes the definitions into the blocker graph.
//
// The findings are the load's, and they are an input rather than a courtesy:
// a Finding is the only record that a task's blocker list is INCOMPLETE --
// a declaration read but not settled, or one that would not parse, yields no
// blockers at all (see FindingKind) -- and the definitions alone cannot say
// which tasks those are. A graph built from definitions alone would report
// such a task Ready, which is the one failure nothing downstream can detect:
// telling somebody a task is startable when an edge nobody read says
// otherwise. So the findings come in, the tasks they name are held, and
// Incomplete and Refine answer for them.
//
// The returned findings are the ones given, in order, plus the graph's own.
// Nothing is dropped: the caller carries one worklist.
//
// A cycle is among the graph's own findings and not an error, because the
// first consumer's `main` holds one today -- between BC-26 and BC-27 -- and a
// build that failed on a cycle would fail every verb on the day the tool
// lands. The error is for an edge no query could ever evaluate, which is a
// defect in a Grammar rather than a line somebody wrote.
func BuildGraph(defs map[string]Def, findings []Finding) (Graph, []Finding, error) {
	ids := slices.Sorted(maps.Keys(defs))
	g := Graph{
		nodes:      make(map[string]node, len(defs)),
		incomplete: make(map[string]struct{}),
	}
	for _, id := range ids {
		def := defs[id]
		blockers, err := expand(id, def.Blockers, ids)
		if err != nil {
			return Graph{}, nil, err
		}
		g.nodes[id] = node{blockers: blockers, hasCriteria: len(def.Criteria) > 0}
	}
	for _, f := range findings {
		// A finding naming no task names nothing to hold.
		if f.Task != "" && incompletesDefinition(f.Kind) {
			g.incomplete[f.Task] = struct{}{}
		}
	}

	out := make([]Finding, 0, len(findings))
	out = append(out, findings...)
	return g, append(out, g.cycles()...), nil
}

// Unresolved lists the prerequisites of task that are not yet satisfied for
// op, in order and named once each. It is a lookup and nothing more.
//
// A prerequisite no definition declares is unresolved whatever the log says
// about that id. The definition is what says what accepting the prerequisite
// meant, so resolving an id on a status alone would let a mistyped edge be
// satisfied by a coincidence of naming; the unknown edge holds the task,
// where dropping it would release it.
//
// An incomplete definition is invisible here, because there is nothing to
// list: a flagged declaration yields no blockers at all. That is what
// Incomplete is for, and why readiness is Refine's to decide rather than
// something a caller can infer from an empty list.
func (g Graph) Unresolved(task string, op GateOp, st map[string]State) []string {
	var held []string
	for _, b := range g.nodes[task].blockers {
		if b.On != op || g.released(b, st) {
			continue
		}
		// The blockers are sorted by task, so one prerequisite's edges are
		// adjacent and the last name appended is the only one to compare.
		if len(held) == 0 || held[len(held)-1] != b.Task {
			held = append(held, b.Task)
		}
	}
	return held
}

// Incomplete reports that pitmaster did not read the whole of what a task
// declares, so no judgment that rests on having read it may be made. Refine
// is the one that matters: such a task is held at Draft and never reports
// Ready.
//
// It answers for a task no definition declares as well, when a finding named
// one. The point is that it is true wherever the reading fell short.
func (g Graph) Incomplete(task string) bool {
	_, held := g.incomplete[task]
	return held
}

// Declares reports whether a definition declares this id, which is what makes
// an edge to it evaluable.
//
// It is exported for the gates. A prerequisite nothing declares holds its task
// for ever -- released answers false for it whatever the log says -- and a
// gate has to say THAT rather than that the prerequisite has not reached its
// release yet, which is what a reader of `blocked:BC-99` goes and checks
// (gate.go, RefusalUndeclared).
func (g Graph) Declares(task string) bool {
	_, declared := g.nodes[task]
	return declared
}

// Refine returns the status to report for a task, given the states the log
// folded to.
//
// This is the half of the status the fold cannot reach. Fold leaves a
// registered task at Draft because the log records neither what a task
// depends on nor what finished means for it; both live in the definitions, so
// Blocked and Ready come from here. Nothing past the claim gate moves: a
// claimed, merged or accepted task is work the log says happened, and the
// fold's rule holds -- a blocker is no reason to relabel it.
//
// A task the fold left at Ready is re-asked along with the drafts. The fold
// writes Ready for one event, a withdrawn claim, and all that event says is
// that nobody holds the task; a blocker may have closed behind the claim, or
// the criteria it was claimed against may be gone, and reporting Ready on the
// fold's word alone would call such a task startable.
//
// The refinement lives on the graph rather than in the status layer because
// every input it needs is already here and correct by construction: the
// edges, their expansion, whether the definition was read in full, and
// whether it carries criteria. A status layer given the same job would have
// to take a definitions map beside the graph, and the two could describe
// different trees.
//
// Draft is the floor and Ready is never an answer by default. The order of
// the questions is the design's: a task with no criteria is a Draft whatever
// its blockers say, because `draft` means nobody has written down what
// finished looks like, which is a different thing to report than `blocked`.
func (g Graph) Refine(task string, st map[string]State) Status {
	status := st[task].Status
	if status != StatusDraft && status != StatusReady {
		return status
	}
	n, declared := g.nodes[task]
	if !declared || g.Incomplete(task) || !n.hasCriteria {
		return StatusDraft
	}
	if len(g.Unresolved(task, OpClaim, st)) > 0 {
		return StatusBlocked
	}
	return StatusReady
}

// released reports whether a blocker's prerequisite has reached the release
// the edge names.
//
// ReleaseMerged opens at Shipped as well as Done, which is the whole reason
// the two conditions exist: a task's own follow-ups are not held behind its
// acceptance, and 24 of the first consumer's declarations already ask for
// exactly that. ReleaseDone opens only at Done.
func (g Graph) released(b Blocker, st map[string]State) bool {
	if _, declared := g.nodes[b.Task]; !declared {
		return false
	}
	switch st[b.Task].Status {
	case StatusDone:
		return true
	case StatusShipped:
		return b.Rel == ReleaseMerged
	default:
		return false
	}
}

// cycles finds the loops in the graph and reports each as a finding.
//
// The walk runs over the union of the edges, claim and close together: a task
// waiting to start on one that cannot close until it does is a deadlock
// whichever gate each edge holds.
//
// One finding is reported per edge that closes a loop. That is not every
// elementary cycle -- there can be exponentially many of those -- and it is
// what somebody settling the plan needs: one line per place the order doubles
// back on itself.
//
// Tasks and their edges are both walked in sorted order, so the same
// definitions yield the same findings however the map hands them over.
// Without that the set would change from run to run and no two readers could
// agree on what the graph said.
func (g Graph) cycles() []Finding {
	const (
		unseen = iota
		onPath
		walked
	)
	state := make(map[string]int, len(g.nodes))
	var path []string
	var found []Finding

	var walk func(id string)
	walk = func(id string) {
		state[id] = onPath
		path = append(path, id)
		for _, next := range g.successors(id) {
			switch state[next] {
			case onPath:
				// The edge closes a loop: the path from where it returns to,
				// which is the loop in the order the declarations put it in.
				found = append(found, cycleFinding(path[slices.Index(path, next):]))
			case unseen:
				walk(next)
			}
		}
		path = path[:len(path)-1]
		state[id] = walked
	}

	for _, id := range slices.Sorted(maps.Keys(g.nodes)) {
		if state[id] == unseen {
			walk(id)
		}
	}
	return found
}

// successors lists the tasks one task's edges reach: sorted, named once each,
// and only those a definition declares. An edge to a task nothing declares is
// unresolved and named, which is a different report; it cannot be part of a
// loop either, having no edges of its own.
func (g Graph) successors(id string) []string {
	var out []string
	for _, b := range g.nodes[id].blockers {
		if _, declared := g.nodes[b.Task]; !declared {
			continue
		}
		if len(out) == 0 || out[len(out)-1] != b.Task {
			out = append(out, b.Task)
		}
	}
	return out
}

// cycleFinding renders one loop as a finding. Every task in the loop is named
// in order and the first is repeated at the end, so a reader can follow the
// loop without reconstructing the edge that closes it.
//
// Loc is empty. A loop lies between definitions rather than on any one line,
// and a Def does not carry the file it was read from; the tasks are named in
// Msg, which is what a worklist is read from.
func cycleFinding(loop []string) Finding {
	named := make([]string, 0, len(loop)+1)
	named = append(named, loop...)
	named = append(named, loop[0])
	return Finding{
		Kind: FindingCycle,
		Task: loop[0],
		Msg:  "the blocker graph holds a cycle: " + strings.Join(named, cycleArrow),
	}
}

// expand turns one definition's declaration into the graph's edges: the
// quantifier becomes every other task, an edge no query could evaluate is
// refused, and the result is sorted and deduplicated so that no answer
// depends on the order the declaration was written in.
//
// Ranges are not expanded here, because they are already gone: a Blocker
// names one task, and a dialect expands `BC-23 to BC-26` where it reads the
// declaration. That order is the design's and it matters -- a range whose
// endpoint becomes two tasks means nothing, so every range is explicit before
// anything splits a task.
func expand(id string, blockers []Blocker, ids []string) ([]Blocker, error) {
	out := make([]Blocker, 0, len(blockers))
	for _, b := range blockers {
		if err := evaluable(id, b); err != nil {
			return nil, err
		}
		if b.Task != everyTask {
			out = append(out, b)
			continue
		}
		// Read literally the quantifier includes its issuer, which would give
		// the one task whose job is to depend on everything a self-edge, and
		// so a cycle. It is every OTHER task.
		for _, other := range ids {
			if other != id {
				out = append(out, Blocker{Task: other, On: b.On, Rel: b.Rel})
			}
		}
	}
	slices.SortFunc(out, compareBlockers)
	return slices.Compact(out), nil
}

// compareBlockers orders two edges by the prerequisite they name, then the
// operation they hold, then the release they wait for.
func compareBlockers(a, b Blocker) int {
	return cmp.Or(
		cmp.Compare(a.Task, b.Task),
		cmp.Compare(a.On, b.On),
		cmp.Compare(a.Rel, b.Rel),
	)
}

// evaluable refuses an edge that no query could ever answer for.
//
// A cycle is data in the tracked repository and so a finding. An operation or
// a release no gate implements is a defect in a Grammar, and keeping it would
// leave an edge that matches no query at all: an edge dropped in silence,
// which is the one failure this design has no answer to. It is refused loudly
// instead, naming the definition that declared it.
//
// A zero value is refused with the rest. ReleaseDone is the default a
// declaration that says nothing about release gets, and that default is
// applied where the declaration is read; by the time a Blocker exists its
// release is written down. Accepting the zero value here would give one edge
// two spellings, which Def.Hash -- it hashes Rel -- reads as two different
// definitions.
func evaluable(id string, b Blocker) error {
	switch b.On {
	case OpClaim, OpClose:
	default:
		return fmt.Errorf("task %s declares a blocker on %s with an operation %q no gate implements",
			id, b.Task, b.On)
	}
	switch b.Rel {
	case ReleaseMerged, ReleaseDone:
	default:
		return fmt.Errorf("task %s declares a blocker on %s with a release condition %q no gate implements",
			id, b.Task, b.Rel)
	}
	return nil
}

// incompletesDefinition reports whether a finding of this kind means
// pitmaster did not read the whole of what a task declares.
//
// FindingFlagged and FindingUnparsed are the measured cases: a declaration
// read but not settled takes no blockers at all, and one that will not parse
// takes none either, so the task looks unblocked to every query while an
// unread edge says otherwise. FindingUnparsed also reports a criteria file
// that will not read, which is not an edge at all; it fails safe the same
// way, since a task whose criteria nobody could read has none and is not
// claimable on that count either.
//
// FindingDuplicate is the third, and it is the easy one to miss: a second
// definition claiming an id is dropped before its declaration is ever read,
// so the id's edges are one of two declarations and nothing says which.
//
// FindingUnknown is not incompleteness either, and the reason is no longer
// that it does not matter. A declaration naming an id no definition declares
// is an ERROR (owner, 2026-12-14: a dependency must name a task that is
// defined, and anything else is an error), and it is reported as one -- at
// SeverityError from the load (reconcile.go, severityOf), and by a refusal of
// its own, claim:undeclared:<id>, that says the prerequisite does not exist
// rather than that it has not shipped (gate.go, RefusalUndeclared).
//
// Incompleteness would bury all of that. It holds the task at Draft and
// raises claim:incomplete, the same refusal an unparsed declaration raises,
// so a typo'd BC-99 would be indistinguishable from a line nobody could
// parse -- and the one thing somebody settling a dangling edge needs is the
// id that is missing. The edge WAS read: what is wrong is where it points,
// which a reading cannot be incomplete about.
//
// A kind nobody has classified here counts as incomplete. The cost of holding
// a task that was startable is a question somebody answers; the cost of
// releasing one that was not is the failure this design exists to prevent.
func incompletesDefinition(kind FindingKind) bool {
	switch kind {
	case FindingFlagged, FindingUnparsed, FindingDuplicate:
		return true
	case FindingUnknown:
		return false
	default:
		return true
	}
}
