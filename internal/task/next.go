package task

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// `next` answers what to start, so that nobody who has the board works it out
// from the board. The list is an instruction and not a report: whoever has a
// free slot starts its first line, and several of them can start its lines side
// by side.
//
// The order is derived and never stored, for the reason a status is. A priority
// is a judgment somebody makes about one task, so it is an event with an actor
// and a reason; what the priorities come to, over the tasks that wait and the
// ones in progress, changes with every start and every close, and a stored
// answer would be a second record to keep in step with the first.

// NextOpts is what one call of `next` asks for.
type NextOpts struct {
	Output Output

	// Tags narrow what is listed to the tasks carrying every one of them. What
	// each task sorts by, and which of two that conflict goes first, are decided
	// over the whole board all the same: two callers each asking for a unit of
	// their own must not be handed the two halves of a conflict.
	Tags []Tag

	// Limit is the most tasks to list, and 0 is all of them.
	Limit int

	// Freshness is how current the board is, as in RenderOpts.
	Freshness Freshness
}

// Next is what can be started, first to start on top, and what cannot.
type Next struct {
	// Tasks can each be started now, and can all be in progress together. None is in
	// the way of a more urgent one that is otherwise free to start.
	Tasks []NextRow `yaml:"tasks"`

	// LeftOut could each be started now too, but conflicts with a task that goes
	// first, which its ConflictsWith names: one on the list, or a more urgent one
	// that waits only for its own conflicts (goesFirst). Where a limit cut the list
	// short these are the ones it passed over on the way.
	LeftOut []NextRow `yaml:"left_out,omitempty"`

	// Held is what holds the work up where Tasks is empty: the unfinished tasks
	// nearest to a start, which are those that wait on no blocked task of the same
	// selection. Anything further off is waiting for one of these.
	Held []Row `yaml:"held,omitempty"`

	Freshness Freshness `yaml:"freshness"`
}

// NextRow is one task of the list. Both numbers are always written, 0 included:
// they are what the order of the document is read by.
type NextRow struct {
	ID    string            `yaml:"id"`
	Title string            `yaml:"title,omitempty"`
	Tags  map[string]string `yaml:"tags,omitempty"`

	// Priority is the task's own, and EffectivePriority the one it sorts by: the
	// highest among itself and every unfinished task that waits for it, directly
	// or through others (waitsFor). InheritedFrom names the task that one belongs
	// to, where it is not this one.
	Priority          int64  `yaml:"priority"`
	EffectivePriority int64  `yaml:"effective_priority"`
	InheritedFrom     string `yaml:"inherited_from,omitempty"`

	// ConflictsWith names the tasks that keep this one off the list.
	ConflictsWith []string `yaml:"conflicts_with,omitempty"`

	// Waived names the refusals an override on the task already covers. A task
	// that has any reads as blocked on the board, and a start of it is let
	// through.
	Waived []string `yaml:"waived,omitempty"`
}

// weight is what a task sorts by, and the comparison form of the task it comes
// from.
type weight struct {
	by   int64
	from string
}

// weigh decides what every unfinished task sorts by, and lists their comparison
// forms in that order: the highest first, and among equals the one the board got
// first.
//
// Taken from the highest priority down, each task hands its own to whatever it
// waits for that has none yet, and so on along the graph. The first to reach a
// task is the highest that waits for it, so each is reached once, and a loop ends
// where it began. What a task waits for is read off the board and never off these
// numbers, so none of them is an argument for another. A finished or removed task
// passes nothing on: nobody waits through it.
func weigh(b Board) (order []string, weights map[string]weight) {
	unfinished := slices.DeleteFunc(slices.Collect(maps.Keys(b.tasks)), b.finished)
	slices.SortFunc(unfinished, func(x, y string) int {
		return cmp.Or(
			cmp.Compare(b.tasks[y].def.Priority, b.tasks[x].def.Priority),
			cmp.Compare(b.tasks[x].place, b.tasks[y].place))
	})
	weights = make(map[string]weight, len(unfinished))
	for _, from := range unfinished {
		by := b.tasks[from].def.Priority
		reach := []string{from}
		for len(reach) > 0 {
			key := reach[len(reach)-1]
			reach = reach[:len(reach)-1]
			if _, reached := weights[key]; reached || b.finished(key) {
				continue
			}
			weights[key] = weight{by: by, from: from}
			if b.tasks[key].def.Priority == by {
				weights[key] = weight{by: by, from: key}
			}
			reach = append(reach, waitsFor(b, key)...)
		}
	}
	slices.SortFunc(unfinished, func(x, y string) int {
		return cmp.Or(
			cmp.Compare(weights[y].by, weights[x].by),
			cmp.Compare(b.tasks[x].place, b.tasks[y].place))
	})
	return unfinished, weights
}

// waitsFor lists, in their comparison form, the tasks that have to be done before
// this one can be: its dependencies, and what the work in progress it conflicts
// with waits for in its turn. That work holds this task until it ends, and it
// cannot be accepted before what it waits for is done.
//
// The work itself is not one of them. It is under way, so no place in the order
// would hasten it, and with the number of the task it holds it would no longer be
// the less urgent of the two, which is how its brief comes to name that task
// (HoldsUp).
func waitsFor(b Board, id string) []string {
	def, _ := b.Def(id)
	out := make([]string, 0, len(def.Dependencies))
	for _, on := range def.Dependencies {
		out = append(out, NormalizeID(on))
	}
	if b.Status(id) == StatusInProgress {
		return out
	}
	for _, with := range b.HeldByConflict(id) {
		for _, r := range notOverridden(dependencyRefusals(b, with), b.State(with).ForcedOver) {
			out = append(out, NormalizeID(r.Subject))
		}
	}
	return out
}

// finished reports a task there is nothing left to do about: one accepted, one
// taken off the board, or an id the log holds nothing for.
func (b Board) finished(id string) bool {
	f, held := b.tasks[NormalizeID(id)]
	return !held || f.status == StatusDone || f.status == StatusRemoved
}

// NewNext builds the list.
//
// A task is on it where a start would be let through (startStanding), with one
// kind held back: work that has merged. A start of that is let through because it
// is how somebody takes it over to accept it, and there is nothing in it for a
// free slot to do.
func NewNext(b Board, opts NextOpts) Next {
	out := Next{Tasks: []NextRow{}, Freshness: opts.Freshness}
	order, weights := weigh(b)
	chosen := make(map[string]bool, len(order))
	for _, key := range order {
		if opts.Limit > 0 && len(out.Tasks) == opts.Limit {
			break
		}
		if b.tasks[key].status == StatusShipped {
			continue
		}
		if len(startStanding(b, key)) > 0 {
			continue
		}
		row := newNextRow(b, key, weights[key])
		for _, with := range b.tasks[key].def.Conflicts {
			if chosen[NormalizeID(with)] || goesFirst(b, weights, with, key) {
				row.ConflictsWith = append(row.ConflictsWith, with)
			}
		}
		// Chosen over the whole board, and listed where the tags ask for it.
		chosen[key] = len(row.ConflictsWith) == 0
		switch {
		case !holdsTags(b, key, opts.Tags):
		case chosen[key]:
			out.Tasks = append(out.Tasks, row)
		default:
			out.LeftOut = append(out.LeftOut, row)
		}
	}
	if len(out.Tasks) == 0 {
		out.Held = nearest(b, order, opts.Tags)
	}
	return out
}

// goesFirst reports whether a task is to go ahead of another it conflicts with:
// it is the more urgent of the two, and nothing keeps it from starting, or only
// conflicts do. Started now, the other would hold it in its turn.
//
// It may be startable and off the list all the same, for a task above it there.
// The list is there to be started, so that one counts as in progress already.
//
// A place kept for a task held by work that cannot end (canEnd) would be kept for
// good: the task to hold back may be the very one that work waits for. The same
// goes for a task that waits for anything else itself, since no end of a conflict
// lets it start.
func goesFirst(b Board, weights map[string]weight, id, other string) bool {
	if weights[NormalizeID(id)].by <= weights[NormalizeID(other)].by || b.Status(id) == StatusShipped {
		return false
	}
	return !slices.ContainsFunc(startStanding(b, id), func(r Refusal) bool {
		return r.Kind != RefusalConflict || !canEnd(b, r.Subject)
	})
}

// canEnd reports whether a close of work in progress could be accepted with nothing
// more than an answer to each criterion. It could not where the work waits for a
// task that is not done and nobody forced it past that one, nor where it has no
// criteria: somebody can force a start of such a task, and the acceptance asks
// again.
func canEnd(b Board, id string) bool {
	return !slices.ContainsFunc(closeStanding(b, id, nil), func(r Refusal) bool { return r.Kind != RefusalUncovered })
}

// HoldsUp lists the tasks that go first (goesFirst) of the ones this task
// conflicts with, where it is in progress or could be started: what it holds up, or
// would. The start gate lets it through all the same, `next` being advice, so the
// brief is where whoever starts it reads this.
func HoldsUp(b Board, id string) []string {
	switch b.Status(id) {
	case StatusInProgress:
	case StatusShipped:
		return nil
	default:
		if len(startStanding(b, id)) > 0 {
			return nil
		}
	}
	def, _ := b.Def(id)
	_, weights := weigh(b)
	return slices.DeleteFunc(def.Conflicts, func(with string) bool { return !goesFirst(b, weights, with, id) })
}

func newNextRow(b Board, id string, w weight) NextRow {
	def, _ := b.Def(id)
	row := NextRow{
		ID: def.ID, Title: def.Title, Tags: def.Tags,
		Priority: def.Priority, EffectivePriority: w.by,
	}
	if !SameID(w.from, id) {
		row.InheritedFrom = b.Spelling(w.from)
	}
	for _, r := range StartRefusals(b, id) {
		row.Waived = append(row.Waived, r.Name())
	}
	return row
}

// nearest is the rows of Held, in the order the tasks sort.
func nearest(b Board, order []string, tags []Tag) []Row {
	blocked := func(id string) bool { return b.Status(id) == StatusBlocked && holdsTags(b, id, tags) }
	var out []Row
	for _, key := range order {
		if !holdsTags(b, key, tags) || len(startStanding(b, key)) == 0 && b.Status(key) != StatusShipped {
			continue
		}
		// A task in a loop waits on a blocked one like any other, and the loop is
		// what holds everything behind it.
		if blocked(key) && !b.Cyclic(key) && slices.ContainsFunc(b.Unresolved(key), blocked) {
			continue
		}
		out = append(out, newRow(b, key))
	}
	return out
}

// WriteNext writes the list, in the rendering the options chose. As in Render,
// both the rendering and the freshness report are refused before anything is
// written.
func WriteNext(w io.Writer, b Board, opts NextOpts) error {
	if err := validFreshness(opts.Freshness); err != nil {
		return err
	}
	switch opts.Output {
	case OutputYAML:
		return writeYAML(w, NewNext(b, opts))
	case OutputText:
		return writeNextText(w, NewNext(b, opts), opts.Tags)
	default:
		return fmt.Errorf("no rendering is called %q; it is %q or %q", opts.Output, OutputText, OutputYAML)
	}
}

// heldShown is how many of the held tasks the text lists. The nearest few are
// what somebody can do something about, and `status --detail` has the rest.
const heldShown = 10

// writeNextText writes the list for a person, or for an agent that reads one line
// of it: a task's line opens with its id, and where there is a task to start the
// first line is the one to start first, with no heading over it.
func writeNextText(w io.Writer, n Next, tags []Tag) error {
	out := bufio.NewWriter(w)
	if len(n.Tasks) == 0 {
		fmt.Fprintln(out, nothingToStart(n, tags))
	}
	writeNextRows(out, "", n.Tasks)
	if len(n.LeftOut) > 0 {
		fmt.Fprintf(out, "\nleft out, each conflicting with a task that goes first\n")
		writeNextRows(out, "  ", n.LeftOut)
	}
	if len(n.Held) > 0 {
		fmt.Fprintf(out, "\nnearest to a start\n")
		writeHeld(out, n.Held)
	}
	fmt.Fprintln(out)
	writeFreshness(out, n.Freshness, freshnessLabel)
	return out.Flush()
}

// nothingToStart is the line an empty list opens with. A selection that holds no
// unfinished task says so, a tag nothing carries being a mistyped one most of the
// time.
func nothingToStart(n Next, tags []Tag) string {
	switch {
	case len(n.LeftOut)+len(n.Held) > 0:
		return "nothing to start"
	case len(tags) > 0:
		return "nothing to start: no unfinished task carries " + tagged(tags)
	default:
		return "nothing to start: the board holds no unfinished task"
	}
}

// writeNextRows writes one line per task: its id, the priority it sorts by, its
// title, and whatever else there is to say about its being here.
func writeNextRows(out io.Writer, indent string, rows []NextRow) {
	ids, numbers, titles := 0, 0, 0
	for i := range rows {
		ids = max(ids, len(Safe(rows[i].ID)))
		numbers = max(numbers, len(strconv.FormatInt(rows[i].EffectivePriority, 10)))
		titles = max(titles, min(titleWidth, len(Safe(rows[i].Title))))
	}
	for i := range rows {
		r := &rows[i]
		var notes []string
		if r.InheritedFrom != "" {
			notes = append(notes, fmt.Sprintf("for %s, its own is %d", r.InheritedFrom, r.Priority))
		}
		if len(r.ConflictsWith) > 0 {
			notes = append(notes, "conflicts with "+strings.Join(r.ConflictsWith, " "))
		}
		if len(r.Waived) > 0 {
			notes = append(notes, "past "+strings.Join(r.Waived, " "))
		}
		line := fmt.Sprintf("%s%-*s  %*d  %-*s  %s", indent, ids, Safe(r.ID),
			numbers, r.EffectivePriority, titles, Safe(r.Title), Safe(strings.Join(notes, "  ")))
		fmt.Fprintln(out, strings.TrimRight(line, " "))
	}
}

// writeHeld writes the nearest tasks, each with where it stands and what holds it
// there. The words are the board's own (note), and a draft says why it is one.
func writeHeld(out io.Writer, rows []Row) {
	more := max(0, len(rows)-heldShown)
	rows = rows[:len(rows)-more]
	ids, titles := 0, 0
	for i := range rows {
		ids = max(ids, len(Safe(rows[i].ID)))
		titles = max(titles, min(titleWidth, len(Safe(rows[i].Title))))
	}
	for i := range rows {
		why := note(&rows[i])
		if rows[i].State == StatusDraft {
			why = strings.TrimSpace("no criteria  " + why)
		}
		line := fmt.Sprintf("  %-*s  %-*s  %-*s  %s", ids, Safe(rows[i].ID), statusWidth, statusText(rows[i].State),
			titles, Safe(rows[i].Title), Safe(why))
		fmt.Fprintln(out, strings.TrimRight(line, " "))
	}
	if more > 0 {
		fmt.Fprintf(out, "  and %d more, which status --detail lists\n", more)
	}
}
