package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// writeBrief writes what an implementer of one task needs: what the
// definition says finishing it means, what it waits for, what the log says
// about it, and whatever either gate refuses right now.
//
// It is what show prints and what a claim that landed prints back. The two
// share it on purpose: an implementer re-dispatched onto a task it already
// holds must not be locked out of its brief by its own claim, so the
// read-only verb prints the same thing the claim does.
//
// The plan excerpt is the heading as the load read it. A definition carries
// its heading text and not the file it was read from (def.go, Def), so the
// prose under that heading is not reachable from this layer; naming the
// heading is what lets a reader find it.
func writeBrief(w io.Writer, s session, states map[string]task.State, id string) {
	def, declared := s.defs[id]
	st := states[id]

	fmt.Fprintf(w, "%s  %s\n", id, statusName(s.graph.Refine(id, states)))
	if !declared {
		fmt.Fprintf(w, "  no definition pitmaster read declares %s: nothing says what it waits for,"+
			" and nothing says what finishing it would mean\n", id)
	}
	if def.Title != "" {
		fmt.Fprintf(w, "  title     %s\n", def.Title)
	}
	if def.Unit != "" {
		fmt.Fprintf(w, "  unit      %s\n", def.Unit)
	}
	if def.Heading != "" {
		fmt.Fprintf(w, "  plan      %s\n", def.Heading)
	}
	if st.Claimant != "" {
		fmt.Fprintf(w, "  claimant  %s\n", st.Claimant)
	}

	writeCriteria(w, id, def, declared)
	writeBlockers(w, s, states, id, def)
	writeExceptions(w, s, states, id)
	writeTaskFindings(w, s, id)
}

// writeCriteria writes the obligations a close has to answer, numbered by the
// position a recorded result names.
func writeCriteria(w io.Writer, id string, def task.Def, declared bool) {
	fmt.Fprintf(w, "\ncriteria\n")
	if len(def.Criteria) == 0 {
		if declared {
			fmt.Fprintf(w, "  none: the definition of %s says nothing about what finishing it means,"+
				" so the claim gate holds it\n", id)
		}
		return
	}
	for i, c := range def.Criteria {
		fmt.Fprintf(w, "  %d  %s", i, c.Text)
		if len(c.Command) > 0 {
			fmt.Fprintf(w, " [%s]", strings.Join(c.Command, " "))
		}
		fmt.Fprintln(w)
	}
}

// writeBlockers writes the prerequisites the definition declares and, apart
// from them, what each gate is still waiting for.
//
// The two are separate because they answer different questions and the graph
// is the only thing that can answer the second: a declaration nobody settled
// yields no blockers at all and still holds the task, so an empty list beside
// a gate that waits is not a contradiction (graph.go, Graph.Incomplete).
func writeBlockers(w io.Writer, s session, states map[string]task.State, id string, def task.Def) {
	fmt.Fprintf(w, "\nblockers\n")
	if len(def.Blockers) == 0 {
		fmt.Fprintf(w, "  none declared\n")
	}
	for _, b := range def.Blockers {
		fmt.Fprintf(w, "  %s  on=%s  release=%s\n", b.Task, b.On, b.Rel)
	}
	if waiting := s.graph.Unresolved(id, task.OpClaim, states); len(waiting) > 0 {
		fmt.Fprintf(w, "the claim waits on       %s\n", strings.Join(waiting, ", "))
	}
	if waiting := s.graph.Unresolved(id, task.OpClose, states); len(waiting) > 0 {
		fmt.Fprintf(w, "the acceptance waits on  %s\n", strings.Join(waiting, ", "))
	}
}

// writeExceptions writes the overrides that still stand and what each gate
// refuses as things are. A refusal is printed with the name a force would
// have to quote, so overriding one is a copy rather than a guess.
func writeExceptions(w io.Writer, s session, states map[string]task.State, id string) {
	if standing := task.Unlapsed(s.graph, s.defs, states, id); len(standing) > 0 {
		fmt.Fprintf(w, "\noverrides that still stand\n")
		for _, name := range standing {
			fmt.Fprintf(w, "  %s\n", name)
		}
	}
	writeRefusals(w, "the claim gate refuses", task.ClaimRefusals(s.graph, s.defs, states, id))
	writeRefusals(w, "the acceptance gate refuses", task.CloseRefusals(s.graph, s.defs, states, id))
}

func writeRefusals(w io.Writer, heading string, refusals []task.Refusal) {
	if len(refusals) == 0 {
		return
	}
	fmt.Fprintf(w, "\n%s\n", heading)
	for _, r := range refusals {
		fmt.Fprintf(w, "  %s\n", r)
	}
}

func writeTaskFindings(w io.Writer, s session, id string) {
	findings := s.about(id)
	if len(findings) == 0 {
		return
	}
	fmt.Fprintf(w, "\nfindings\n")
	for _, f := range findings {
		fmt.Fprintf(w, "  %s\n", f)
	}
}
