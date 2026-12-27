package cli

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// writeBrief writes what somebody working on one task needs: what finishing it
// means, what it waits for, what has already been answered, and whatever
// either gate refuses right now.
//
// It is what show prints and what a start that landed prints back. The two
// share it on purpose: an implementer re-dispatched onto a task it already
// holds must not be locked out of its brief by its own claim, so the read-only
// verb prints the same thing the start does.
//
// Every value here comes out of the log, which is a branch people push to. The
// free-form ones -- a title, a claimant, a criterion's text and its command, a
// tag's value, why a task was removed -- go through task.Whole before they reach
// the terminal, never a bare %s (task/status.go, THE RULE). Whole rather than
// Shown because this is the rendering somebody decides what to do next from: a
// title cut at the bound is half a statement and a command cut at it cannot be
// run. The gate lines below keep the bound, each being one sentence of a list,
// and the name an override records sits after the value there, where a cut cannot
// reach it.
//
// The constrained ones -- an id, a criterion's name, a tag's key, a refusal's
// name -- print as they stand, because the decoder refuses an event carrying
// one that is not printable (task/event.go, Event.validate).
func writeBrief(w io.Writer, b task.Board, id string) {
	def, declared := b.Def(id)
	st := b.State(id)

	// The spelling echoed back is the one the task was defined under, never the
	// one that was typed: `show t-9` answers about `T-9` and says `T-9`
	// (task/board.go, Board.Spelling).
	named := b.Spelling(id)

	fmt.Fprintf(w, "%s  %s\n", task.Safe(named), statusName(b.Status(id)))
	if !declared {
		fmt.Fprintf(w, "  the board holds no task %s: nothing says what it waits for,"+
			" and nothing says what finishing it would mean\n", task.Safe(named))
	}
	if def.Title != "" {
		fmt.Fprintf(w, "  title     %s\n", task.Whole(def.Title))
	}
	if labels := tagline(def.Tags); labels != "" {
		fmt.Fprintf(w, "  tags      %s\n", labels)
	}
	if def.Priority != 0 {
		fmt.Fprintf(w, "  priority  %d\n", def.Priority)
	}
	if st.Claimant != "" {
		fmt.Fprintf(w, "  claimant  %s\n", task.Whole(st.Claimant))
	}
	if st.Merged && b.Status(id) != task.StatusDone {
		fmt.Fprintf(w, "  merged    and still to be accepted or reworked\n")
	}
	if st.Withdrawal != nil {
		fmt.Fprintf(w, "  accepted  withdrawn by %s: %s\n", task.Whole(st.Withdrawal.Actor), task.Whole(st.Withdrawal.Reason))
	}
	if st.Status == task.StatusRemoved {
		fmt.Fprintf(w, "  removed   by %s: %s\n", task.Whole(st.Removal.Actor), task.Whole(st.Removal.Reason))
	}

	writeCriteria(w, b, named, def, declared)
	writeDependencies(w, b, named, def)
	writeConflicts(w, b, def)
	writeExceptions(w, b, named)
}

// tagline is a task's tags as one value of the brief's label column: every
// pair in key order, as the tag verb itself reports a set it wrote.
//
// One line, under the label `tags`, because a line per tag put `unit` and
// `area` in the very column `title` and `claimant` occupy, and a reader of
// `  area      "core"` had nothing to tell a label somebody invented from one
// the tool defines. The YAML says it correctly -- the pairs are under `tags:`
// -- and this is the same statement laid out for a person.
//
// The key is Safe and the value is Whole, as they were a line each: a tag's
// value is free text out of the log, and the quotes are also what keeps a value
// holding a comma from reading as two pairs.
func tagline(tags map[string]string) string {
	pairs := make([]string, 0, len(tags))
	for _, key := range slices.Sorted(maps.Keys(tags)) {
		pairs = append(pairs, task.Safe(key)+"="+task.Whole(tags[key]))
	}
	return strings.Join(pairs, ", ")
}

// writeCriteria writes the obligations an acceptance has to answer, each under
// the name a result names it by, what kind of obligation it is, and whether
// anything has answered it.
//
// The kind is first in the bracket because it is what the criterion ASKS, where
// the rest is what the log says it got: a `command` criterion names a check
// somebody could run, and a `judgment` one can only ever be settled by
// somebody's word (task/def.go, ObligationKind). Before this the two were
// indistinguishable here -- both read `[answered against <tree>]` -- and the
// only difference was the `$` line under one of them, which is an absence a
// reader has to notice.
func writeCriteria(w io.Writer, b task.Board, id string, def task.Def, declared bool) {
	fmt.Fprintf(w, "\ncriteria\n")
	if len(def.Criteria) == 0 {
		if declared {
			fmt.Fprintf(w, "  none: nothing says what finishing %s means, so the start gate holds it\n", task.Safe(id))
		}
		return
	}
	width := 0
	for _, c := range def.Criteria {
		width = max(width, len(task.Safe(c.Name)))
	}
	commanded := false
	for _, c := range def.Criteria {
		kind := c.Obligation()
		answer, answered := b.Answer(id, c.Name)
		mark := "unanswered"
		switch {
		case answered:
			mark = "answered"
			if answer.Tree != "" {
				mark += " against " + task.Safe(answer.Tree)
			}
		case b.Outdated(id, c.Name):
			mark += ": its last answer is from before the retraction"
		}
		fmt.Fprintf(w, "  %-*s  %s  [%s, %s]\n", width, task.Safe(c.Name), task.Whole(c.Text), kind, mark)
		if kind == task.CommandObligation {
			commanded = true
			fmt.Fprintf(w, "  %-*s  $ %s\n", width, "", task.Whole(c.Command))
		}
	}
	if commanded {
		// The one thing this rendering must not let a reader infer. A `command`
		// criterion reading `answered` says that something was recorded against
		// it, and NOT that anybody ran the command: pitmaster runs none, and what
		// a result carries is data it never reads (design, "It does not run a
		// criterion's command", "It does not verify a result"). So the line says
		// so, and names the verb that prints the evidence.
		//
		// It prints only where the task declares a criterion a command could
		// settle, which is where the inference is available to make. Its absence
		// therefore restates the rows above it -- every criterion here is
		// `judgment` -- and never makes a claim about an answer, which is the
		// trap a marker on the board would have fallen into.
		fmt.Fprintf(w, "  pitmaster ran no command: an answer is whatever was recorded, and history %s prints it\n",
			task.Safe(id))
	}
}

// writeDependencies writes what the task waits on and which of those are not
// yet done.
func writeDependencies(w io.Writer, b task.Board, id string, def task.Def) {
	fmt.Fprintf(w, "\ndependencies\n")
	if len(def.Dependencies) == 0 {
		fmt.Fprintf(w, "  none\n")
	}
	for _, on := range def.Dependencies {
		fmt.Fprintf(w, "  %s  %s\n", task.Safe(on), statusName(b.Status(on)))
	}
	if waiting := b.Unresolved(id); len(waiting) > 0 {
		named := make([]string, 0, len(waiting))
		for _, on := range waiting {
			named = append(named, task.Safe(on))
		}
		fmt.Fprintf(w, "waits on  %s\n", strings.Join(named, ", "))
	}
}

// writeConflicts writes the tasks this one may not be in progress beside, each
// with where it stands: the one in progress is the one that holds this task, and
// the start gate names it below. It writes nothing for a task with no conflict,
// as the brief writes no tags line for one with no tags.
func writeConflicts(w io.Writer, b task.Board, def task.Def) {
	if len(def.Conflicts) == 0 {
		return
	}
	fmt.Fprintf(w, "\nconflicts\n")
	for _, with := range def.Conflicts {
		fmt.Fprintf(w, "  %s  %s\n", task.Safe(with), statusName(b.Status(with)))
	}
	if beside := b.Beside(def.ID); len(beside) > 0 {
		named := make([]string, 0, len(beside))
		for _, with := range beside {
			named = append(named, task.Safe(with))
		}
		fmt.Fprintf(w, "in progress beside  %s\n", strings.Join(named, ", "))
	}
	if up := task.HoldsUp(b, def.ID); len(up) > 0 {
		named := make([]string, 0, len(up))
		for _, with := range up {
			named = append(named, task.Safe(with))
		}
		label := "would hold up"
		if b.Status(def.ID) == task.StatusInProgress {
			label = "holds up"
		}
		fmt.Fprintf(w, "%s  %s: more urgent, with nothing but conflicts in the way\n", label, strings.Join(named, ", "))
	}
}

// writeExceptions writes the overrides that still stand and what each gate
// refuses as things are. A refusal is printed with the name an override records
// it under, so forcing past one is a copy rather than a guess.
//
// EACH OVERRIDE SAYS WHETHER IT REACHES THE NEXT GATE, and that is not
// decoration. The first list is the overrides whose refusal still holds, and
// only some facts carry to a later act (task/gate.go, carries). Printing the
// two kinds alike is exactly how a task with no criteria came to read as
// closable: a reader saw `incomplete` listed as an override that stands, saw
// the acceptance gate refuse `incomplete` below it, and had nothing in front of
// them saying which of those two the next close would act on.
//
// A name in the first list and again in a gate's is the ordinary reading and
// not a contradiction, whichever marker it carries: the gate lines are each
// gate's answer as things stand. Before overrides named facts rather than gates
// the two lists could not share a name, and a reader had to match
// `start:blocked:D-1` against `close:blocked:D-1` by eye to work out which gate
// an exception had reached.
//
// A `violated` override is never in the first list. Its refusal is about an edge
// or a conflict somebody is about to declare, which no reading of a board can
// raise, so nothing here reports what `depend --force` or `conflict --force`
// waived -- `history` does, and the
// row's `!forced` says the state rests on one (task/gate.go, RefusalViolated).
// Nor is a `conflict` or a `claimed` one, which covered a start that has landed
// (task/gate.go, Unlapsed).
func writeExceptions(w io.Writer, b task.Board, id string) {
	if standing := task.Unlapsed(b, id); len(standing) > 0 {
		fmt.Fprintf(w, "\noverrides that still stand\n")
		width := 0
		for _, name := range standing {
			width = max(width, len(name))
		}
		for _, name := range standing {
			// A refusal's name is what an override records verbatim, so it
			// prints as it stands: the decoder is what makes every part of it
			// printable (task/event.go, Event.validate). What follows it is
			// this program's own bytes.
			fmt.Fprintf(w, "  %-*s  %s\n", width, name, reach(name))
		}
	}
	writeRefusals(w, "the start gate refuses", task.StartRefusals(b, id))
	writeRefusals(w, "the acceptance gate refuses", task.CloseRefusals(b, id, nil))
	// What record refuses gets no heading of its own. Its one refusal is the
	// acceptance gate's first question (task/gate.go, RecordRefusals), so a
	// heading for it would print that gate's own line a second time.
}

// reach is how far one recorded override goes, as the one sentence that
// answers it.
//
// It is said per override and not once under the heading, because the answer is
// per fact and a reader deciding what to do next is reading one row. A legend
// would put the rule where the name is not.
func reach(name string) string {
	if task.Carries(name) {
		return "carries to every gate that asks"
	}
	if strings.HasPrefix(name, string(task.RefusalUncovered)+":") {
		return "asked again at every close"
	}
	return "asked again at every gate"
}

// writeRefusals writes one gate's answer as things stand, a refusal to a line
// and each with the name an override records it under.
//
// A NAME THAT IS NOT TO BE COPIED SAYS SO HERE. A reader is told to put the
// name in the parentheses on a --force, and no override reaches `unadded`,
// `accepted` or `removed`, so the line that offers the name carries the note and
// the act that does get past it (task/gate.go, Refusal.Unwaivable). Leaving it to
// the refusal a force then meets would be the reading the carry hole was read
// with: a name among a gate's refusals, and nothing beside it saying what the
// next act does about a force naming it.
//
// Both halves are this program's own bytes. The refusal's sentence is already
// neutralized and bounded where it carries a criterion's text (task/gate.go,
// Refusal.String), and the note holds nothing but a sentence from that package
// (task/status.go, THE RULE).
func writeRefusals(w io.Writer, heading string, refusals []task.Refusal) {
	if len(refusals) == 0 {
		return
	}
	fmt.Fprintf(w, "\n%s\n", heading)
	for _, r := range refusals {
		fmt.Fprintf(w, "  %s\n", r)
		if note := r.Unwaivable(); note != "" {
			fmt.Fprintf(w, "    %s\n", note)
		}
	}
}
