package task

import (
	"bufio"
	"fmt"
	"io"
	"iter"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DefaultGroup is the tag the board groups by when a caller names none.
//
// A unit is a tag and not a field (def.go, Def.Tags), so grouping by one is
// grouping by a tag key like any other -- and this one is the key the first
// consumer's board is read by every day.
const DefaultGroup = "unit"

// RenderOpts is what the rendering needs that the board does not carry.
type RenderOpts struct {
	// Output is the rendering to write. The zero value is refused rather than
	// defaulting, so a caller that forgot to say gets a message instead of a
	// rendering it did not choose.
	Output Output

	// Tags are the tags a task must carry to be on the board at all: every
	// pair, ANDed. None of them selects every task.
	//
	// Unlike Group and Groups this is not a lens over the same tasks. It is
	// which tasks are being asked about, so BOTH renderings apply it and the
	// counts are the counts of what was asked for -- a board narrowed to a
	// unit that says "12 tasks" about the whole log would be answering a
	// question nobody asked. A value is compared as written, the empty one
	// included: a tag that marks rather than measures carries one, and
	// `--tag ready=` asks for exactly that.
	Tags []Tag

	// Group is the tag key the board is grouped by. Empty means DefaultGroup.
	//
	// It shapes the picture and nothing else: the YAML carries every task's own
	// tags and no grouping at all (yaml.go, Listing), so the verb refuses the
	// two together rather than reading a flag it would then ignore.
	Group string

	// Groups are the groups to render, in the order they are rendered. As with
	// Group, this shapes the picture only.
	//
	// They are given rather than derived because a group whose tasks have all
	// been accepted, or that nothing carries the tag for yet, has no task to
	// derive it from -- and a board that quietly loses such a group is smaller
	// than the board it claims to be, which is what the hand-kept bar it
	// replaces did. A group a task names and this list does not is rendered
	// after these, in order, so naming the wrong groups cannot drop a task
	// either.
	Groups []string

	// Detail asks for the rows under the summary: every group's heading and a
	// row for every task in it. Without it the text rendering is the summary
	// alone.
	//
	// The rows are asked for because they are the part that grows with every
	// task the board gains, and the summary is what a person runs this for. As
	// with Group this shapes the picture only: the YAML is every task whatever
	// this says, a caller of it having asked for the tasks by asking for it.
	Detail bool

	// Color asks for the marks to be drawn in color. It shapes the picture, as
	// Group does, and less than any other option: a color repeats what its
	// mark already says, so the board is the same board without it, and the
	// YAML has none to give.
	Color bool

	// Freshness is how current the board is: where this copy stands against the
	// origin it last heard, and where sync's last shipment sits in the log
	// (freshness.go).
	//
	// It is required, as Output is, and the zero value is refused rather than
	// defaulted. It is neither a lens nor a selection: Tags says which tasks are
	// being asked about and Group lays them out, while this says how much to
	// trust the answer -- so BOTH renderings carry it and NEITHER narrows it.
	Freshness Freshness
}

// View is the board as the text rendering needs it: the grouping a person
// reads it under, the groups in the order they are rendered, and the counts.
//
// It is the picture's own model and nothing is emitted from it. The grouping is
// a lens rather than a fact -- a unit is a tag like any other and the board may
// group by any of them -- so what a caller parses is flat (yaml.go, Listing).
type View struct {
	// Group is the tag key the rows were grouped by.
	Group string

	Groups []Group

	// Removed are the tasks taken off the board, in id order. They are in no
	// group, because a group is work to do.
	Removed []RemovedRow

	Totals Counts

	// Detail is whether the rows are written under the summary (RenderOpts).
	Detail bool

	// Color is whether the marks are drawn in color (RenderOpts).
	Color bool

	// Freshness is how current the board is, carried through unchanged: the
	// grouping is a lens over the rows and says nothing about the log's own
	// standing against origin.
	Freshness Freshness
}

// Group is one group's tasks and its counts.
type Group struct {
	// Name is the value of the grouping tag, and empty for the tasks that do
	// not carry it at all.
	Name string

	// Tasks are the group's rows in id order. A group with no tasks has none,
	// and still has an entry here and an empty list rather than none.
	Tasks []Row

	Counts Counts
}

// RemovedRow is one removed task as the text rendering lists it.
type RemovedRow struct {
	ID    string
	Title string

	// Reason is why nobody is going to do the task, in the words of whoever
	// removed it.
	Reason string
}

// Row is one task's line on the board, and one task of the YAML listing.
//
// The two renderings share it so that they cannot come to spell one fact two
// ways. Its keys are the derived vocabulary -- `state`, `claimant`,
// `blocked_on`, `blocked_by_conflict`, `in_progress_beside`, `forced`,
// `forced_over`, `defined` -- and
// `show` emits the same keys for the same facts (yaml.go, Task); what `show`
// adds is depth, the dependencies, the conflicts and the criteria themselves,
// which the board deliberately does not carry for every task.
type Row struct {
	ID    string `yaml:"id"`
	Title string `yaml:"title,omitempty"`

	// State is what the board reports, and the renderer does not revise it. The
	// empty value is a task the log holds events for and no definition added
	// (fold.go, Status), and it is rendered as it stands: a second opinion about
	// state here is how two records start disagreeing.
	State Status `yaml:"state"`

	// Tags are the task's own, which is what makes the listing flat: a caller
	// groups by whichever of them it cares about, rather than by the one a flag
	// chose for the picture.
	Tags map[string]string `yaml:"tags,omitempty"`

	// Priority is the task's own, and absent where it is 0. What `next` sorts the
	// task by is that verb's to say (next.go).
	Priority int64 `yaml:"priority,omitempty"`

	Claimant string `yaml:"claimant,omitempty"`

	// Forced reports that the task's state rests on an override, and it is
	// never cleared once set (fold.go, State.Forced). ForcedOver names every
	// refusal an override waived, by the fact rather than the act that met it,
	// lapsed ones included; whether one still stands is the reconciliation's
	// question (reconcile.go, FindingForced).
	Forced     bool     `yaml:"forced,omitempty"`
	ForcedOver []string `yaml:"forced_over,omitempty"`

	// BlockedOn names the dependencies holding the task, and only for a task
	// they are the reason for. Past the start gate an unresolved dependency no
	// longer explains the state, and reporting one there would read as a state
	// the board does not hold.
	BlockedOn []string `yaml:"blocked_on,omitempty"`

	// BlockedByConflict names the tasks in progress that the task conflicts
	// with, under BlockedOn's rule. It is a key of its own because what clears it
	// differs: a task in BlockedOn has to be done, and one here has only to stop
	// being in progress.
	BlockedByConflict []string `yaml:"blocked_by_conflict,omitempty"`

	// InProgressBeside names the tasks in progress that a task in progress
	// conflicts with: what the conflict was declared to keep apart. It is here
	// whether or not somebody forced it, being where the two stand; which it was is
	// the reconciliation's question (reconcile.go, FindingOverlap).
	InProgressBeside []string `yaml:"in_progress_beside,omitempty"`

	// Defined reports that a definition added the task. A row without one
	// carries no title and no criteria anybody could accept it against.
	Defined bool `yaml:"defined"`
}

// Counts is how many tasks hold each status, and how many rest on an override.
//
// Every field is written even when it is zero, so that a reader never has to
// tell an absent count from a count of none. One field per status rather than
// a map: the stored statuses are frozen (fold.go), and a named field is what a
// consumer of the YAML writes against.
//
// Removed is the one count outside the others. A removed task is work nobody is
// going to do, so it is not one of Tasks and a percentage of Tasks is a
// percentage of the work there is. Nor is it in Forced, which counts tasks out
// of that same total.
type Counts struct {
	Tasks      int `yaml:"tasks"`
	Unadded    int `yaml:"unadded"`
	Draft      int `yaml:"draft"`
	Blocked    int `yaml:"blocked"`
	Ready      int `yaml:"ready"`
	InProgress int `yaml:"in_progress"`
	Shipped    int `yaml:"shipped"`
	Done       int `yaml:"done"`
	Forced     int `yaml:"forced"`
	Removed    int `yaml:"removed"`
}

// Render writes the board, in the rendering the options chose.
//
// Both halves of the options are refused before anything is written: the
// rendering, and the freshness report every rendering of a board carries. A
// board whose freshness nothing read is a board that reads as current because
// it says nothing, which is the failure the report exists for.
func Render(w io.Writer, b Board, opts RenderOpts) error {
	switch opts.Output {
	case OutputYAML, OutputText:
	default:
		return fmt.Errorf("no rendering is called %q; it is %q or %q", opts.Output, OutputText, OutputYAML)
	}
	if err := validFreshness(opts.Freshness); err != nil {
		return err
	}
	if opts.Output == OutputYAML {
		return writeYAML(w, NewListing(b, opts))
	}
	return writeView(w, NewView(b, opts))
}

// Selected is the tasks the options ask about: every task the board holds when
// no tag was named, and otherwise the ones carrying every tag that was.
//
// What it narrows is the rows, never the fold. A dependency the selection
// leaves out still holds the task that waits on it, and `blocked_on` still
// names it: the board was narrowed to a question, and narrowing it must not
// change the answer the log gives. The ids come back in the board's order,
// which is id order, so a narrower board is the same board with rows missing
// rather than a second ordering of one.
//
// A task no definition added carries no tags, so it is on a filtered board
// only when nothing was filtered on. That is the honest answer -- nothing says
// what tags it would carry -- and `status` with no --tag is still where the
// whole log is read.
func Selected(b Board, tags []Tag) []string {
	ids := b.IDs()
	if len(tags) == 0 {
		return ids
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if holdsTags(b, id, tags) {
			out = append(out, id)
		}
	}
	return out
}

// holdsTags reports whether a task holds every tag named, by key and by value.
func holdsTags(b Board, id string, tags []Tag) bool {
	def, _ := b.Def(id)
	for _, t := range tags {
		value, held := def.Tags[t.Key]
		if !held || value != t.Value {
			return false
		}
	}
	return true
}

// NewView builds the grouped board the text rendering writes.
func NewView(b Board, opts RenderOpts) View {
	key := opts.Group
	if key == "" {
		key = DefaultGroup
	}
	ids := Selected(b, opts.Tags)
	view := View{
		Group:     key,
		Detail:    opts.Detail,
		Color:     opts.Color,
		Freshness: opts.Freshness,
	}
	grouped := make(map[string][]string, len(ids))
	for _, id := range ids {
		def, _ := b.Def(id)
		if b.Status(id) == StatusRemoved {
			view.Removed = append(view.Removed, RemovedRow{
				ID: def.ID, Title: def.Title, Reason: b.State(id).Removal.Reason,
			})
			view.Totals.Removed++
			continue
		}
		grouped[def.Tags[key]] = append(grouped[def.Tags[key]], id)
	}

	view.Groups = make([]Group, 0, len(grouped))
	for _, name := range groupOrder(opts.Groups, grouped) {
		members := grouped[name]
		group := Group{Name: name, Tasks: make([]Row, 0, len(members))}
		for _, id := range members {
			row := newRow(b, id)
			group.Tasks = append(group.Tasks, row)
			group.Counts.add(row)
		}
		view.Groups = append(view.Groups, group)
		view.Totals.merge(group.Counts)
	}
	return view
}

// groupOrder is the groups to render: the ones the options named, in the order
// they were named and once each, then every other group a task names, in
// order. Nothing a task names is left out, whatever the options say.
func groupOrder(wanted []string, present map[string][]string) []string {
	order := make([]string, 0, len(wanted)+len(present))
	seen := make(map[string]struct{}, len(wanted)+len(present))
	for _, name := range wanted {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		order = append(order, name)
	}
	for _, name := range slices.Sorted(maps.Keys(present)) {
		if _, listed := seen[name]; !listed {
			seen[name] = struct{}{}
			order = append(order, name)
		}
	}
	return order
}

// newRow builds one task's row.
func newRow(b Board, id string) Row {
	def, declared := b.Def(id)
	state := b.State(id)
	row := Row{
		ID:       def.ID,
		Title:    def.Title,
		State:    b.Status(id),
		Tags:     def.Tags,
		Priority: def.Priority,
		Claimant: state.Claimant,
		Forced:   state.Forced,
		// The state's list is already a copy (board.go, Board.State), and the
		// row travels to a caller that may keep it.
		ForcedOver: state.ForcedOver,
		Defined:    declared,
	}
	if row.State == StatusBlocked {
		// The board's own spellings, as everywhere a rendering names an id: a
		// reader looks these up in the rows beside them (board.go, Spelling).
		row.BlockedOn = spellings(b, b.Unresolved(id))
		row.BlockedByConflict = b.HeldByConflict(id)
	}
	row.InProgressBeside = b.Beside(id)
	return row
}

// add counts one row, a removed task's in Removed and nowhere else.
//
// A status with no field here panics rather than going uncounted. The stored
// statuses are frozen and the board answers with one of them, so an unknown
// one is a defect in this package; the alternative is a Tasks count that does
// not equal the sum of the rest, which is a board that quietly loses a task --
// the failure the whole design refuses.
func (c *Counts) add(r Row) {
	if r.State == StatusRemoved {
		c.Removed++
		return
	}
	c.Tasks++
	if r.Forced {
		c.Forced++
	}
	switch r.State {
	case statusUnadded:
		c.Unadded++
	case StatusDraft:
		c.Draft++
	case StatusBlocked:
		c.Blocked++
	case StatusReady:
		c.Ready++
	case StatusInProgress:
		c.InProgress++
	case StatusShipped:
		c.Shipped++
	case StatusDone:
		c.Done++
	default:
		panic(fmt.Sprintf("task: the board has no count for status %q, held by %s", r.State, r.ID))
	}
}

// merge adds another set of counts to these.
func (c *Counts) merge(o Counts) {
	c.Tasks += o.Tasks
	c.Unadded += o.Unadded
	c.Draft += o.Draft
	c.Blocked += o.Blocked
	c.Ready += o.Ready
	c.InProgress += o.InProgress
	c.Shipped += o.Shipped
	c.Done += o.Done
	c.Forced += o.Forced
	c.Removed += o.Removed
}

// The picture's marks and widths. A task is one cell of its group's row, drawn
// with its status's mark; the flood bar measures acceptance alone, so it draws
// what is accepted and what has shipped with their marks, and everything else
// with one shade.
const (
	markDone       = "█" // a full block: accepted
	markShipped    = "▒" // a medium shade: shipped, not accepted
	markInProgress = "●"
	markReady      = "○"
	markBlocked    = "×"
	markDraft      = "·"
	markUnadded    = "!"
	glyphOpen      = "░" // a light shade: the flood bar's band for all that is not accepted

	totalWidth = 60

	// rowWidth is the most cells a group's row is given. It is a number and
	// not the terminal's width, so that the board is the same board piped,
	// pasted or printed.
	rowWidth = 60
)

// The colors a mark is drawn in where the board is colored, each the parameter
// of the escape sequence that selects it.
const (
	sgrGreen   = "32"
	sgrMagenta = "35"
	sgrYellow  = "33"
	sgrBlue    = "94" // the bright one: plain blue is lost on a dark terminal
	sgrRed     = "31"
	sgrFaint   = "2" // faint, and not a gray a palette may draw in its background color
)

// band is one status as the picture draws it: the mark a task holding it is a
// cell of, the color that mark is drawn in where the board is colored, and the
// words the legend names it by.
type band struct {
	status Status
	mark   string
	color  string
	legend string
}

// bands are the statuses a cell can show, in the order a row lays them: what
// is accepted first, then what is closest to it.
//
// `shipped` has a mark nothing shares. Merging it into any other is precisely
// the confusion this tool was built to end -- in the records it replaces,
// merged and unaccepted work looked identical to work in progress, and
// eighteen finished tasks sat unaccepted with nothing saying so. The marks
// differ in shape and not only in shade, so a row reads the same where nothing
// colors it: a color repeats its mark and says nothing the mark does not.
//
// The legend names the first two on the axis the flood bar measures, which is
// acceptance and never merging. `not merged` was the hand-kept
// board's vocabulary, and it read as a claim about a merge in a tool where a
// task may be accepted with no pull request at all.
var bands = [...]band{
	{StatusDone, markDone, sgrGreen, "accepted"},
	{StatusShipped, markShipped, sgrMagenta, "shipped, not accepted"},
	{StatusInProgress, markInProgress, sgrYellow, "in progress"},
	{StatusReady, markReady, sgrBlue, "ready"},
	{StatusBlocked, markBlocked, sgrRed, "blocked"},
	{StatusDraft, markDraft, sgrFaint, "draft"},
	{statusUnadded, markUnadded, sgrRed, "no definition"},
}

// paint draws text in a color, where the board is colored.
//
// These are the only escape sequences the text rendering writes, and every one
// is spelled in this file. A value out of the log reaches a terminal through
// Safe whatever the board is drawn in, so a color is never a way for a title
// to act on one (THE RULE, below).
func paint(text, color string, on bool) string {
	if !on || text == "" {
		return text
	}
	return "\x1b[" + color + "m" + text + "\x1b[0m"
}

// holding is how many tasks hold one status. A status with no field panics, as
// it does where the counts are added up (Counts.add).
func holding(c Counts, s Status) int {
	switch s {
	case statusUnadded:
		return c.Unadded
	case StatusDraft:
		return c.Draft
	case StatusBlocked:
		return c.Blocked
	case StatusReady:
		return c.Ready
	case StatusInProgress:
		return c.InProgress
	case StatusShipped:
		return c.Shipped
	case StatusDone:
		return c.Done
	case StatusRemoved:
		return c.Removed
	default:
		panic(fmt.Sprintf("task: the board has no count for status %q", s))
	}
}

// markFor is the mark a task's line is headed with, the one its cell is drawn
// with and in its color. A removed task has neither a cell nor a line among
// the groups.
func markFor(s Status, color bool) string {
	for _, b := range bands {
		if b.status == s {
			return paint(b.mark, b.color, color)
		}
	}
	return " "
}

// groupless is how the human rendering names the tasks that do not carry the
// grouping tag at all. The JSON carries the empty string, which is the fact;
// this is a label, so that a reader is not shown a blank line and left to work
// out what it means.
const groupless = "(untagged)"

// writeView renders the board for a person. The summary is always written:
// what is accepted, as a count and as the flood bar, and where everything else
// stands; how fresh the board is; how many tasks were taken off it where any
// were; a row per group, a cell per task; a legend; and the merged and
// unaccepted work gathered on its own. The board itself, a row per task,
// follows where the view asks for it (RenderOpts.Detail).
//
// Each part after the freshness report writes the blank line above it, so
// that the summary ends on its last line whichever part that is.
//
// Everything goes through one bufio.Writer, whose first write error is sticky
// and is what Flush reports, so a short write is reported once rather than
// after every line.
func writeView(w io.Writer, v View) error {
	out := bufio.NewWriter(w)
	fmt.Fprintln(out, headline(v.Totals))
	fmt.Fprintln(out, bar(v.Totals, totalWidth, v.Color))
	fmt.Fprintln(out, outstanding(v.Totals))
	label := freshnessLabel
	if len(v.Removed) > 0 {
		label = len(removedLabel)
	}
	writeFreshness(out, v.Freshness, label)
	writeRemoved(out, v)
	fmt.Fprintln(out)
	scale := scaleOf(v.Groups)
	writeGroupRows(out, v, scale)
	writeLegend(out, v, scale)
	writeUnaccepted(out, v)
	if v.Detail {
		fmt.Fprintln(out)
		writeRows(out, v)
	}
	return out.Flush()
}

// freshnessLabel is the width the two freshness lines' labels are padded to, so
// that what they say lines up with each other. Where the board has removed
// tasks the line that counts them is under those two, and its longer label is
// the width of all three.
const (
	freshnessLabel = len("origin")
	removedLabel   = "removed"
)

// writeFreshness renders how current the board is, directly under the
// headline, and it renders ALWAYS.
//
// Printing it only on drift was considered and rejected. A line nobody has ever
// seen is a line nobody can read when it finally appears, and worse, its
// absence would have to be read as "in step" -- which is the silent assumption
// the report exists to remove, since an absent line is indistinguishable from
// an older binary, a suppressed flag or a defect. It is also the case that
// matters most: "in step" here is a claim about a CACHE, and only a line that
// prints can say so. The house rule is already this, in two places -- a group
// with no tasks gets a row (writeGroupRows), and every count is written even
// when it is zero (Counts) -- for the same reason both times.
//
// Nothing here goes through Safe. Neither line carries a value from outside
// this process: the states are a frozen set this package spells, the counts are
// integers, and the commit ids are not printed here at all -- `push` and `pull`
// are where a person asks which commit, and this is where they ask whether to
// trust the board (freshness.go, Origin.LastHeard, which the YAML carries).
func writeFreshness(out io.Writer, f Freshness, label int) {
	fmt.Fprintf(out, "%-*s  %s\n", label, "origin", originLine(f.Origin))
	fmt.Fprintf(out, "%-*s  %s\n", label, "sync", syncLine(f.Sync, f.Events))
}

// writeRemoved counts the tasks taken off the board, and lists them with why
// where the view asks for the rows.
//
// Unlike the lines above it this one is written only where there is something
// to count. A board nobody removed anything from is a board none of whose work
// is missing from the totals, which is what a reader takes the totals to say.
func writeRemoved(out io.Writer, v View) {
	if len(v.Removed) == 0 {
		return
	}
	fmt.Fprintf(out, "%s  %s\n", removedLabel, counted(len(v.Removed), "task", "tasks"))
	if !v.Detail {
		return
	}
	ids, titles := 0, 0
	for _, row := range v.Removed {
		ids = max(ids, len(Safe(row.ID)))
		titles = max(titles, min(titleWidth, len(Safe(row.Title))))
	}
	for _, row := range v.Removed {
		line := fmt.Sprintf("  %-*s  %-*s  %s", ids, Safe(row.ID), titles, Safe(row.Title), Safe(row.Reason))
		fmt.Fprintln(out, strings.TrimRight(line, " "))
	}
}

// groupName is a group as the human rendering names it.
func groupName(name string) string {
	if name == "" {
		return groupless
	}
	return Safe(name)
}

// writeGroupRows renders one row per group, the groups with no tasks included:
// a row saying 0/0 is a group somebody has to fill, and a row that is not
// there is a board smaller than it claims to be.
func writeGroupRows(out io.Writer, v View, scale int) {
	names, tallies := 0, 0
	for _, group := range v.Groups {
		names = max(names, len(groupName(group.Name)))
		tallies = max(tallies, len(tally(group.Counts)))
	}
	for _, group := range v.Groups {
		row := "no tasks"
		if group.Counts.Tasks > 0 {
			row = rowOf(group.Counts, scale, v.Color)
		}
		fmt.Fprintf(out, "  %-*s  %*s  %s\n", names, groupName(group.Name), tallies, tally(group.Counts), row)
	}
}

// rowOf is a group's row: its cells, in the order of bands.
func rowOf(c Counts, scale int, color bool) string {
	var row strings.Builder
	for i, n := range cells(c, scale) {
		row.WriteString(paint(strings.Repeat(bands[i].mark, n), bands[i].color, color))
	}
	return row.String()
}

// cells is how many cells each band of a group's row takes where one cell
// stands for scale tasks.
//
// A status that holds a task keeps a cell, however coarse the scale: one
// blocked task in a group of a hundred is the cell a reader is looking for.
// What gives way is the accepted run, which is the one a reader measures and
// does not count. So a row is as long as its tasks make it at that scale, or
// longer by the cells its statuses keep where a small group holds several.
func cells(c Counts, scale int) [len(bands)]int {
	var row [len(bands)]int
	accepted, rest := 0, 0
	for i, b := range bands {
		if b.status == StatusDone {
			accepted = i
			continue
		}
		row[i] = (holding(c, b.status) + scale - 1) / scale
		rest += row[i]
	}
	if c.Done > 0 {
		row[accepted] = max(1, (c.Tasks+scale-1)/scale-rest)
	}
	return row
}

// scaleOf is how many tasks one cell stands for: the smallest whole number at
// which every group's row fits rowWidth, so that the groups are drawn at one
// scale and compare by length. It is 1 while they all fit.
//
// A whole number, and not the fraction that would fill the width exactly, so
// that the picture moves when a group outgrows the row and not each time a
// task is added.
func scaleOf(groups []Group) int {
	widest := 0
	for _, group := range groups {
		widest = max(widest, group.Counts.Tasks)
	}
	// No scale under low can fit, and at widest every status is one cell. A
	// row never grows as its scale does, which is what lets the first scale
	// that fits be searched for.
	low := max(1, (widest+rowWidth-1)/rowWidth)
	return low + sort.Search(max(0, widest-low), func(i int) bool {
		for _, group := range groups {
			length := 0
			for _, n := range cells(group.Counts, low+i) {
				length += n
			}
			if length > rowWidth {
				return false
			}
		}
		return true
	})
}

// writeLegend names the marks the rows are read by, and the scale they are
// drawn at.
//
// It names the marks this board draws and no others: a mark nothing is drawn
// with is a word to read past. The scale is written whatever it is, because a
// line that appears only once a group has outgrown its row is a line nobody
// has learned to look for.
func writeLegend(out io.Writer, v View, scale int) {
	var parts []string
	for _, b := range bands {
		if holding(v.Totals, b.status) > 0 {
			parts = append(parts, paint(b.mark, b.color, v.Color)+" "+b.legend)
		}
	}
	parts = append(parts, "1 cell = "+counted(scale, "task", "tasks"))
	fmt.Fprintf(out, "\n  %s\n", strings.Join(parts, "   "))
}

// writeUnaccepted gathers every merged, unaccepted task in one block. It is
// the one thing on this board that nothing but a close will clear, and the
// reason the board exists at all, so it is named here as well as counted in
// the bar and, among the rows, listed in its group.
//
// That is also why it is part of the summary, tasks though it lists: written
// only with the rows it would sit above them, which on a long board is the
// part that scrolls away.
func writeUnaccepted(out io.Writer, v View) {
	var rows []*Row
	for row := range everyRow(v) {
		if row.State == StatusShipped {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(out, "\nmerged and unaccepted (%d)\n", len(rows))
	width := 0
	for _, row := range rows {
		width = max(width, len(Safe(row.ID)))
	}
	for _, row := range rows {
		fmt.Fprintf(out, "  %-*s  %s\n", width, Safe(row.ID),
			Safe(strings.TrimSpace(row.Claimant+"  "+row.Title)))
	}
}

// writeRows renders the board itself: every group and every task.
func writeRows(out io.Writer, v View) {
	ids, titles := 0, 0
	for row := range everyRow(v) {
		ids = max(ids, len(Safe(row.ID)))
		titles = max(titles, min(titleWidth, len(Safe(row.Title))))
	}
	for _, group := range v.Groups {
		fmt.Fprintf(out, "%s\n", groupName(group.Name))
		if len(group.Tasks) == 0 {
			fmt.Fprintf(out, "  (no tasks)\n\n")
			continue
		}
		for i := range group.Tasks {
			writeRow(out, &group.Tasks[i], ids, titles, v.Color)
		}
		fmt.Fprintln(out)
	}
}

// everyRow iterates every row of the board, so that a measurement or a filter
// is written once rather than per group.
func everyRow(v View) iter.Seq[*Row] {
	return func(yield func(*Row) bool) {
		for i := range v.Groups {
			for j := range v.Groups[i].Tasks {
				if !yield(&v.Groups[i].Tasks[j]) {
					return
				}
			}
		}
	}
}

const (
	// statusWidth is the status column, wide enough for the longest stored
	// value and for the label the zero status is rendered under.
	statusWidth = len("in_progress")

	// titleWidth caps the title column. The notes are the right-hand column
	// and a reader scans them down the page, so the titles are padded to line
	// them up; the cap is what keeps one long title from pushing every note
	// off the terminal, at the price of pushing its own.
	titleWidth = 48
)

// writeRow renders one task: its status's mark, its id, the status the board
// reports, the title, and what the status turns on.
func writeRow(out io.Writer, row *Row, ids, titles int, color bool) {
	line := fmt.Sprintf("  %s %-*s  %-*s  %-*s  %s",
		markFor(row.State, color), ids, Safe(row.ID), statusWidth, statusText(row.State),
		titles, Safe(row.Title), Safe(note(row)))
	fmt.Fprintln(out, strings.TrimRight(line, " "))
}

// statusText renders a status for the status column. Every value is the one
// the JSON form carries, so the two renderings cannot be read as disagreeing;
// the exception is the zero status, which has no stored spelling and is a fact
// about the log rather than a state a task reaches (fold.go, Status).
func statusText(s Status) string {
	if s == statusUnadded {
		return "unadded"
	}
	return string(s)
}

// note is what a row's status turns on: who holds the work, what holds it,
// that nobody has accepted it, and whether it rests on an override.
//
// The shipped note is the point of the whole rendering. Its row already
// carries a mark of its own and the word `shipped`; saying outright that
// nobody has accepted it is the third distinction, because a reader must never
// have to work out which of `shipped` and `in_progress` is the one waiting on
// them.
func note(row *Row) string {
	var parts []string
	switch row.State {
	case StatusShipped:
		parts = append(parts, "merged, unaccepted")
	case StatusInProgress:
		parts = append(parts, row.Claimant)
		if len(row.InProgressBeside) > 0 {
			parts = append(parts, "in progress beside "+strings.Join(row.InProgressBeside, " "))
		}
	case StatusBlocked:
		if len(row.BlockedOn) > 0 {
			parts = append(parts, "waits on "+strings.Join(row.BlockedOn, " "))
		}
		if len(row.BlockedByConflict) > 0 {
			parts = append(parts, "conflicts with "+strings.Join(row.BlockedByConflict, " "))
		}
	case statusUnadded, StatusDraft, StatusReady, StatusDone, StatusRemoved:
	}
	if row.Forced {
		parts = append(parts, "!forced")
	}
	if !row.Defined {
		parts = append(parts, "no definition")
	}
	return strings.Join(parts, "  ")
}

// THE RULE, for whoever adds the next message anywhere in this package: DATA
// FROM OUTSIDE THIS PROCESS IS UNTRUSTED. That is the log, because it is a
// branch and a branch is a thing people push to; the forge, because a pull
// request's body is written by whoever opened it; and any file a -f flag
// reads. Every value from one of them that reaches a terminal is neutralized
// and bounded first -- never a bare %s.
//
// The narrower version of this rule, "data from the log", left the forge
// uncovered, which is how a trailer parsed out of a body reached a finding's
// message unquoted.
//
// What a writer chooses is nearly everything, and it divides in two. The
// CONSTRAINED half -- a task id, an actor, a criterion's name, a tag's key, a
// refusal's name -- is refused by the decoder unless it is printable and free
// of the separator a refusal name is cut on, so it prints as it stands
// (event.go, Event.validate). The FREE-FORM half cannot be constrained and is
// enumerated here: a title, a criterion's text and its command, a reason, a
// tag's value, a result's tree, and every key and value of a result's data
// map, which is the widest surface of all because the design says outright
// that nothing interprets it. A newline in one forges a line of this rendering
// and an ANSI escape rewrites the lines above it -- and a board a reader
// cannot trust the lines of is the hand-kept board this tool replaces.
//
// Three renderings, one rule. Shown quotes, for a value printed on its own,
// where quoting is what makes the end of it unambiguous. Safe does not, for a
// value padded into a fixed-width column, where the column is what bounds it
// and quotes would be noise on every row. Whole quotes and does not bound, for
// the brief, where a value is the reader's next act rather than one line of a
// list. All three neutralize.
//
// The YAML form needs neither, and must not be given them. Its encoder does the
// whole job better: a value carrying a colon, a newline, a leading dash or a
// control character comes out as YAML that parses back to the same string, and
// the escapes it writes for the characters a terminal acts on make the document
// safe to look at as well. Neutralizing or bounding a value before handing it
// over would make the document parse back to something the log does not hold,
// which is worse than noisy -- it is wrong, in the one rendering whose purpose
// is to be read by a program. See writeYAML (yaml.go), which is the only place
// a YAML document is written, for the same rule stated where it binds.

// shownMax is how much of a value from outside this process a rendering
// carries. An event id is 64 characters, so nothing pitmaster wrote is ever
// cut, and a kilobyte of escapes cannot bury the line it is on.
const shownMax = 96

// Shown renders one value from outside this process for a terminal, printed on
// its own, and it is the one rendering of that policy in this package: the
// board's columns, a gate's refusal, a reconciliation's finding and the log
// layer's own messages about a commit pitmaster did not write all go through
// this or through Safe beside it.
//
// Quoted, because a value carrying terminal escapes would otherwise move the
// cursor, recolour the output or overwrite the lines around it -- and the
// message reporting a hand-made commit must not be a way to disguise one.
// strconv.Quote renders an escape as `\x1b` and a byte that is not valid UTF-8
// as `\x..`, which is also what makes cutting the value mid-rune safe.
// Truncated, because a trailer can be a megabyte long and a refusal nobody can
// read on a screen is its own kind of illegible board.
func Shown(value string) string {
	if len(value) > shownMax {
		return strconv.Quote(value[:shownMax]) + " (truncated)"
	}
	return strconv.Quote(value)
}

// Safe renders one value read out of the log into running text or a
// fixed-width column: neutralized and bounded, and not quoted, because what
// surrounds it is what says where it ends. It is the chokepoint every message
// built from the log goes through, so that no caller has to remember the rule
// per interpolation.
func Safe(value string) string { return bounded(escaped(value)) }

// Whole renders one value from outside this process that its reader has to
// have in full: quoted and neutralized as Shown is, and not bounded.
//
// The bound reads a value as one line of a list, where a cut costs legibility
// and nothing else, because what it elides is readable in a rendering that
// states the thing itself. The brief is that rendering (cli/brief.go): the
// command under a criterion is a line to copy and run, and no other rendering
// for a person carries one at all, so a cut there leaves the reader with a
// command that cannot be run and nowhere else to read it. A criterion's text
// is what the gate lines below it elide, on the promise that the block above
// carries it whole.
//
// Unbounded is not unneutralized: strconv.Quote renders an escape as `\x1b`
// however long the value, so nothing here moves a cursor or rewrites a line
// above. What it can cost is a long line, which is the trade writeYAML
// (yaml.go) and a result's evidence (history.go, RenderHistory) already make:
// the rendering that exists to state a thing does not cut it.
func Whole(value string) string { return strconv.Quote(value) }

// bounded cuts a rendering to shownMax, on a rune boundary, and marks the cut.
// The value it is given is already neutralized, so the cut cannot leave half
// an escape behind.
func bounded(value string) string {
	if len(value) <= shownMax {
		return value
	}
	cut := shownMax
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut] + "…"
}

// escaped neutralizes every character a terminal acts on rather than prints,
// replacing it with the escape that names it -- which says what was there
// without doing it. See THE RULE above.
func escaped(s string) string {
	// A string that is not valid UTF-8 takes the slow path whatever IsPrint
	// says of it. Ranging over one decodes an invalid byte to U+FFFD, which
	// IsPrint calls printable, so a test built on the decoded runes alone
	// would report nothing to do and hand the raw bytes to the terminal.
	if utf8.ValidString(s) && strings.IndexFunc(s, acted) < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, width := utf8.DecodeRuneInString(s[i:])
		switch {
		// A one-byte RuneError is not the character U+FFFD: it is a byte that
		// is not UTF-8 at all, and the byte itself is what goes in the output.
		// Writing U+FFFD in its place would delete the evidence of what was
		// there, and a genuine U+FFFD decodes three bytes wide and passes
		// through as itself.
		case r == utf8.RuneError && width == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case acted(r):
			// QuoteRune frames a rune in single quotes, which no escape of a
			// character this reaches contains.
			b.WriteString(strings.Trim(strconv.QuoteRune(r), "'"))
		default:
			b.WriteString(s[i : i+width])
		}
		i += width
	}
	return b.String()
}

// acted reports a rune a terminal acts on rather than prints: the control
// characters, the line and paragraph separators, and everything else
// unicode.IsPrint excludes.
func acted(r rune) bool { return !unicode.IsPrint(r) }

// bar floods one bar: accepted, then merged and unaccepted, then the rest.
//
// The arithmetic is in integers: each band is rounded to the nearest glyph and
// the second is capped so that the two together never overrun the width. A
// board with no tasks floods to nothing rather than dividing by zero.
func bar(c Counts, width int, color bool) string {
	done, shipped := 0, 0
	if c.Tasks > 0 {
		done = rounded(width*c.Done, c.Tasks)
		shipped = min(width-done, max(0, rounded(width*(c.Done+c.Shipped), c.Tasks)-done))
	}
	return paint(strings.Repeat(markDone, done), sgrGreen, color) +
		paint(strings.Repeat(markShipped, shipped), sgrMagenta, color) +
		paint(strings.Repeat(glyphOpen, width-done-shipped), sgrFaint, color)
}

// rounded divides, to the nearest whole number. Both arguments are counts, so
// neither is negative and half rounds up.
func rounded(num, den int) int { return (2*num + den) / (2 * den) }

// headline is the count the board is read for: how much of the work there is
// has been accepted.
func headline(c Counts) string {
	return fmt.Sprintf("%d of %d accepted (%d%%)", c.Done, c.Tasks, rounded(100*c.Done, max(1, c.Tasks)))
}

// outstanding is where everything the headline leaves out stands, by what it
// waits on: merged work first, which waits on nothing but a close.
//
// Every count is written, a count of none included, so that a reader never
// has to tell an absent count from a count of none. A task no definition added
// is the exception, counted only where there is one: it is a fault in the log
// and not a status work passes through.
func outstanding(c Counts) string {
	line := fmt.Sprintf("%d merged and unaccepted, %d in progress, %d ready, %d blocked, %d draft",
		c.Shipped, c.InProgress, c.Ready, c.Blocked, c.Draft)
	if c.Unadded > 0 {
		line += fmt.Sprintf(", %d with no definition", c.Unadded)
	}
	return line
}

// tally is a group row's count: the fraction of its tasks accepted.
func tally(c Counts) string { return fmt.Sprintf("%d/%d", c.Done, c.Tasks) }
