package task

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The history is the one reading of the log that is not folded.
//
// Every other rendering answers "where does this stand": the board, the brief
// and `show` are the fold's answers, and the fold keeps the latest answer per
// criterion and the current status, because that is what a decision is made
// against. What it drops is the account -- who acted, in what order, with what
// reason, and what the evidence said -- and that account is the whole
// justification for keeping state in an append-only log rather than in a file:
// an event carries an actor and a reason per change, where a Markdown diff
// carries neither. Nothing surfaced it, so the answer to "who closed this, and
// why" was `git log` over a branch of JSON.
//
// It reports the events as they stand and derives nothing. A reader asking
// what happened is asking about the log, so a summary of it -- the fold --
// would be the wrong answer twice over: once for leaving out Monday's failing
// result, and once for being the same answer `show` already gives.
//
// Order is the log's own, oldest first, and there are no times in it. An event
// carries no clock: the log is ordered by position, deliberately, so that two
// copies of one board agree about order without agreeing about a clock
// (design, "The log"). A reader who wants dates has the commits, one per
// append, and `git log` over the branch.

// Chronicle is what the log says happened, in log order: one task's events, or
// every task's.
//
// Task is the id asked about and is empty where the whole board was. It is
// echoed back because the document says what question it answers, which is what
// keeps a file of these from being a pile of events nobody can place.
type Chronicle struct {
	Task string `yaml:"task,omitempty"`

	// Events is in log order and may be empty: the log holds nothing about
	// that id. An id no definition ever added is not an error here, as it is
	// not in `show` -- the log holding nothing about something is an answer.
	Events []Happening `yaml:"events"`
}

// Happening is one event as a history reports it: what it was, who did it, why,
// and what it carried.
//
// It is a rendering of Event and not Event itself, for the reason Task is a
// rendering of Def: the wire form carries two fields that are plumbing -- the
// parent it was appended at and the hash the criteria were pinned by -- and a
// reader asking what happened is not asking about either. What it does carry
// that `show` does not is a result's Data, which is the evidence itself: this
// is the verb that answers for it (yaml.go, Obligation.Tree).
type Happening struct {
	// Task is on every entry, not only the board-wide document, so that one
	// entry lifted out of either says what it is about.
	Task string    `yaml:"task"`
	Kind EventKind `yaml:"kind"`

	// Actor is who acted. It is provenance and not identity (event.go,
	// Event.Actor), and the history is where that provenance is read.
	Actor string `yaml:"actor"`

	// Reason is why, where the act records one: a claim given up, a judgment
	// withdrawn, an override, and any definition verb given --reason.
	Reason string `yaml:"reason,omitempty"`

	Title        string   `yaml:"title,omitempty"`
	Tags         []Tag    `yaml:"tags,omitempty"`
	Dependencies []string `yaml:"dependencies,omitempty"`
	Conflicts    []string `yaml:"conflicts,omitempty"`

	// Priority is the one a prioritized event set, 0 included, and is absent from
	// every other kind.
	Priority *int64 `yaml:"priority,omitempty"`

	Criteria []Criterion `yaml:"criteria,omitempty"`
	Results  []Result    `yaml:"results,omitempty"`

	// Overrides is the refusal one override waived, by the name the fact goes
	// under rather than the act that met it (task/gate.go, Refusal.Name). A
	// --force that waived several is several of these entries, one each.
	Overrides string `yaml:"overrides,omitempty"`

	// Event is the event's own id, which is the content hash the commit that
	// appended it carries in its trailer. It is what ties an entry here to a
	// commit on the branch, and so to the date and the diff git holds for it.
	Event string `yaml:"event"`
}

// NewChronicle is the events a history reports: every event about id, in log
// order, or every event there is where id is empty.
//
// The id is matched as the board matches one, so `history t-9` answers about
// `T-9`: an id is compared case-insensitively everywhere else, and a history
// that answered "nothing happened" to a spelling `show` answers would be the
// one reading of the log that disagrees with the rest.
//
// An event that declares or drops a conflict is about both of its tasks, and is
// in the history of each: left to the end that was typed, the other would hold a
// conflict that nothing in its own account put there.
func NewChronicle(events []Event, id string) Chronicle {
	c := Chronicle{Task: strings.TrimSpace(id)}
	want := NormalizeID(c.Task)
	for i := range events {
		if want == "" || concerns(&events[i], want) {
			c.Events = append(c.Events, happened(events[i]))
		}
	}
	return c
}

// concerns reports whether an event is about a task: it names the task, or it
// declares or drops a conflict with it.
func concerns(e *Event, id string) bool {
	return SameID(e.Task, id) ||
		slices.ContainsFunc(e.Conflicts, func(with string) bool { return SameID(with, id) })
}

// happened renders one event, dropping the two fields that are plumbing.
func happened(e Event) Happening {
	h := Happening{
		Task:         e.Task,
		Kind:         e.Kind,
		Actor:        e.Actor,
		Reason:       e.Reason,
		Title:        e.Title,
		Tags:         e.Tags,
		Dependencies: e.Dependencies,
		Conflicts:    e.Conflicts,
		Criteria:     e.Criteria,
		Results:      e.Results,
		Overrides:    e.Overrides,
		Event:        e.ID(),
	}
	if e.Kind == Prioritized {
		h.Priority = &e.Priority
	}
	return h
}

// asWritten copies the results with the numbers in their data rendered as the
// digits they were written with.
//
// The decoder keeps a number as json.Number so that it re-renders exactly as it
// was written, down to a twenty-digit integer no float holds (event.go,
// Decode). json.Number is a string type, so an encoder quotes it: the one verb
// whose job is to show what the evidence said would answer `exit: "0"` where
// the file said `exit: 0`. A yaml node carrying the digits and no tag is
// emitted as written and resolves back to a number, which keeps both -- the
// exact text the log holds, and the shape it was written in.
//
// It is applied by the two writers and not by NewChronicle, so that the
// Chronicle a caller builds holds what the log holds: the substitution is a
// fact about emitting a document, not about the account. The copy is a copy for
// the same reason -- the event's own map belongs to the log's read and is
// folded from as well, so rendering must not reach back into it.
func asWritten(results []Result) []Result {
	if len(results) == 0 {
		return nil
	}
	out := make([]Result, len(results))
	for i, r := range results {
		out[i] = r
		out[i].Data = plainNumbers(r.Data)
	}
	return out
}

// plainNumbers is asWritten over one map, and over whatever nests inside it.
func plainNumbers(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for key, value := range data {
		out[key] = plainValue(value)
	}
	return out
}

// plainValue is asWritten over one value of any shape a decoded result holds:
// a number, a map, a list, or something no encoder treats specially.
func plainValue(value any) any {
	switch v := value.(type) {
	case json.Number:
		return &yaml.Node{Kind: yaml.ScalarNode, Value: string(v)}
	case map[string]any:
		return plainNumbers(v)
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = plainValue(v[i])
		}
		return out
	default:
		return value
	}
}

// WriteHistory writes the chronicle a caller parses.
//
// The results are rendered rather than emitted as the log holds them, for the
// one reason asWritten states: a number the decoder keeps as text would be
// quoted by the encoder.
func WriteHistory(w io.Writer, events []Event, id string) error {
	c := NewChronicle(events, id)
	for i := range c.Events {
		c.Events[i].Results = asWritten(c.Events[i].Results)
	}
	return writeYAML(w, c)
}

// RenderHistory writes the chronicle a person reads: a line per event, and the
// evidence indented under the acts that carry it.
//
// Every value here comes out of the log, which is a branch people push to, so
// the free-form ones go through Shown and the constrained ones through Safe
// (status.go, THE RULE). A result's Data is the exception and goes through
// writeYAML, which is the stronger guarantee rather than a weaker one: the
// encoder's own quoting is what makes an arbitrary map printable, and it is
// what keeps an output tail whole where Safe would cut it at 96 characters --
// which in the one verb that exists to show the evidence would cut the
// evidence.
func RenderHistory(w io.Writer, events []Event, id string) error {
	c := NewChronicle(events, id)
	subject := "the board"
	if c.Task != "" {
		subject = Safe(c.Task)
	}
	fmt.Fprintf(w, "%s  %s\n", subject, counted(len(c.Events), "event", "events"))

	width := 0
	for i := range c.Events {
		width = max(width, len(c.Events[i].Kind))
	}
	for i := range c.Events {
		h := &c.Events[i]
		line := []string{fmt.Sprintf("  %-*s", width, h.Kind), Safe(h.Actor)}
		if !SameID(h.Task, c.Task) {
			// Every line of the whole board's account, and in one task's a
			// conflict declared from the other end.
			line = append(line, Safe(h.Task))
		}
		if summary := summarize(h); summary != "" {
			line = append(line, summary)
		}
		fmt.Fprintln(w, strings.Join(line, "  "))
		if err := writeEvidence(w, h.Results); err != nil {
			return err
		}
	}
	return nil
}

// summarize is what one event says beside its kind and its actor: the fields
// that kind carries, in the order the act states them.
//
// A kind this does not name renders as its kind and its actor alone, which is
// the truth for Started and Shipped: they carry nothing else. That is why there
// is no exhaustive switch here and no panic for an unanswered kind, unlike the
// fold's table -- a kind that carried something new would print one line too
// thin, where the fold would report a state nobody recorded.
func summarize(h *Happening) string {
	var parts []string
	if h.Title != "" {
		parts = append(parts, Shown(h.Title))
	}
	if len(h.Dependencies) > 0 {
		parts = append(parts, "on "+list(h.Dependencies))
	}
	if len(h.Conflicts) > 0 {
		parts = append(parts, "with "+list(h.Conflicts))
	}
	if h.Priority != nil {
		parts = append(parts, "to "+strconv.FormatInt(*h.Priority, 10))
	}
	if len(h.Criteria) > 0 {
		names := make([]string, 0, len(h.Criteria))
		for _, c := range h.Criteria {
			names = append(names, c.Name)
		}
		parts = append(parts, list(names))
	}
	if len(h.Tags) > 0 {
		parts = append(parts, tagged(h.Tags))
	}
	if h.Overrides != "" {
		// A refusal's name is what an override records verbatim, and every
		// part of it is an id, an actor or a criterion's name the decoder
		// refuses unless it is printable (event.go, Event.validate).
		parts = append(parts, h.Overrides)
	}
	if h.Reason != "" {
		parts = append(parts, Shown(h.Reason))
	}
	return strings.Join(parts, "  ")
}

// tagged renders the tags an event sets or removes. A removal carries the key
// with an empty value, which is how it reads: `area` removed, `area="core"`
// set.
func tagged(tags []Tag) string {
	pairs := make([]string, 0, len(tags))
	for _, t := range tags {
		if t.Value == "" {
			pairs = append(pairs, Safe(t.Key))
			continue
		}
		pairs = append(pairs, Safe(t.Key)+"="+Shown(t.Value))
	}
	return strings.Join(pairs, ", ")
}

// list renders ids or criterion names, which the decoder is what makes safe to
// print as they stand.
func list(names []string) string {
	safe := make([]string, 0, len(names))
	for _, name := range names {
		safe = append(safe, Safe(name))
	}
	return strings.Join(safe, ", ")
}

// writeEvidence writes what an act's results said, under the act that recorded
// them: the criterion each answers, the tree it was produced against where it
// named one, and the data itself.
func writeEvidence(w io.Writer, results []Result) error {
	for _, r := range results {
		answer := "    " + Safe(r.Criterion)
		if r.Tree != "" {
			answer += "  against " + Safe(r.Tree)
		}
		fmt.Fprintln(w, answer)
		if err := writeData(w, r.Data); err != nil {
			return err
		}
	}
	return nil
}

// writeData writes a result's data indented under the criterion it answers.
//
// The keys are sorted, because the document a caller parses is sorted by the
// encoder and two renderings of one result that disagreed about order would be
// one more thing to explain. An empty map writes nothing, though no result the
// verbs admit carries one (def.go, ValidateResults).
func writeData(w io.Writer, data map[string]any) error {
	if len(data) == 0 {
		return nil
	}
	var doc bytes.Buffer
	if err := writeYAML(&doc, plainNumbers(data)); err != nil {
		return err
	}
	for line := range strings.SplitSeq(strings.TrimRight(doc.String(), "\n"), "\n") {
		fmt.Fprintf(w, "      %s\n", line)
	}
	return nil
}

// counted renders "1 event" and "2 events". The cli layer has its own of these
// and keeps it: one caller is not a reason to export a plural from the package
// that owns the log.
func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
