package task

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Format is the shape Render writes the board in.
type Format string

const (
	// FormatHuman is the rendering a person reads.
	FormatHuman Format = "human"

	// FormatJSON is the machine form, and it round-trips: what Render emits,
	// a reader parses back into the Board that NewBoard built.
	FormatJSON Format = "json"
)

// RenderOpts is what the rendering needs that the definitions and the folded
// state do not carry.
type RenderOpts struct {
	// Format is the shape to write. The zero value is refused rather than
	// defaulting, so a caller that forgot to say gets a message instead of a
	// rendering it did not choose.
	Format Format

	// Audit asks for the audit view, which names every close with no
	// witnessed result and every override that still stands. See NewAudit.
	Audit bool

	// Units are the units to render, in the order they are rendered.
	//
	// They are given rather than derived because a unit whose definitions
	// have all been deleted, or whose plan file holds none yet, has no
	// definition to derive it from -- and a board that quietly loses such a
	// unit is smaller than the board it claims to be, which is what the
	// Python bar it replaces did. A unit a definition names and this list
	// does not is rendered after these, in id order, so naming the wrong
	// units cannot drop a task either.
	Units []string

	// Graph decides the half of the status the fold cannot reach, through
	// Graph.Refine, and answers what holds a blocked task. The rendering asks
	// it rather than reading the definitions itself: every input the question
	// needs is already correct by construction on the graph (graph.go,
	// Graph.Refine).
	Graph Graph

	// Events is the log the audit view reads. The question it answers --
	// whether a close recorded a result a command produced -- is about the
	// evidence on the events, which no State carries.
	Events []Event
}

// Board is the whole rendering as data. The JSON form is this value, so
// everything a reader of `--json` can know is a field here.
// Every list here is present in the JSON even when it is empty, except the
// ones a reader treats as exceptions -- Undeclared, and the per-row and
// per-entry lists -- which are omitted. A consumer walks the board's
// structure unconditionally and asks about the exceptions.
type Board struct {
	Units []Unit `json:"units"`

	// Undeclared is every task the log holds events for that no definition
	// declares: a definition deleted after the work was accepted, or an id
	// somebody mistyped into an event. It is rendered rather than dropped,
	// because losing state quietly is the failure this design refuses
	// everywhere, and it is counted in Totals for the same reason.
	Undeclared []Row `json:"undeclared,omitempty"`

	Totals Counts `json:"totals"`

	// Audit is present only when it was asked for, and then whether or not it
	// found anything: an audit that ran and found nothing is a different
	// report from one that never ran.
	Audit *AuditReport `json:"audit,omitempty"`
}

// Unit is one unit's tasks and its counts.
type Unit struct {
	Name string `json:"unit"`

	// Tasks are the unit's rows in id order. A unit with no definitions has
	// none, and still has an entry here and an empty list rather than none.
	Tasks []Row `json:"tasks"`

	Counts Counts `json:"counts"`
}

// Row is one task's line on the board.
type Row struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`

	// Status is what Graph.Refine reports, and the renderer does not revise
	// it. The empty value is a task the log holds events for but has never
	// registered (fold.go, Status), and it is rendered as it stands: a second
	// opinion about status here is how two records start disagreeing.
	Status Status `json:"status"`

	Claimant string `json:"claimant,omitempty"`

	// Forced reports that the task's state rests on an override, and it is
	// never cleared once set (fold.go, State.Forced). ForcedOver names every
	// refusal the overrides quoted, lapsed ones included; whether one still
	// stands is the audit view's question.
	Forced     bool     `json:"forced,omitempty"`
	ForcedOver []string `json:"forced_over,omitempty"`

	// BlockedOn names the prerequisites holding the task, and only for a task
	// the blockers are the reason for. Past the claim gate an unresolved edge
	// no longer explains the status, and reporting one there would read as a
	// status the board does not hold.
	BlockedOn []string `json:"blocked_on,omitempty"`

	// Defined reports that a definition declares the task. A row without one
	// carries no title and no criteria anybody could close it against.
	Defined bool `json:"defined"`
}

// Counts is how many tasks hold each status, and how many rest on an
// override.
//
// Every field is written even when it is zero, so that a reader never has to
// tell an absent count from a count of none. One field per status rather than
// a map: the stored statuses are frozen (fold.go), and a named field is what
// a consumer of `--json` writes against.
type Counts struct {
	Tasks        int `json:"tasks"`
	Unregistered int `json:"unregistered"`
	Draft        int `json:"draft"`
	Blocked      int `json:"blocked"`
	Ready        int `json:"ready"`
	InProgress   int `json:"in_progress"`
	Shipped      int `json:"shipped"`
	Done         int `json:"done"`
	Forced       int `json:"forced"`
}

// Render writes the board.
//
// What it renders is what the state says. The one status known to be wrong
// today -- a claim given up on a task that had already shipped reports
// `ready`, because the fold's rows key on status and kind alone -- is
// rendered as `ready`. Correcting it here would make the renderer a second
// opinion about status, and two records that disagree is the failure this
// tool exists to end; deriving shipments from merged pull requests heals it
// where the fold can see it.
func Render(w io.Writer, defs map[string]Def, st map[string]State, opts RenderOpts) error {
	board := NewBoard(defs, st, opts)
	switch opts.Format {
	case FormatJSON:
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(board); err != nil {
			return fmt.Errorf("writing the board as JSON: %w", err)
		}
		return nil
	case FormatHuman:
		return writeBoard(w, board)
	default:
		return fmt.Errorf("no rendering is called %q; it is %q or %q", opts.Format, FormatHuman, FormatJSON)
	}
}

// NewBoard builds the board Render renders.
//
// It is exported because the JSON form is this value: a reader that parses
// `--json` parses into a Board, and a spec that pins the round-trip needs the
// same value the renderer wrote.
func NewBoard(defs map[string]Def, st map[string]State, opts RenderOpts) Board {
	byUnit := make(map[string][]string, len(defs))
	for id, def := range defs {
		byUnit[def.Unit] = append(byUnit[def.Unit], id)
	}

	order := unitOrder(opts.Units, byUnit)
	board := Board{Units: make([]Unit, 0, len(order))}
	for _, name := range order {
		ids := byUnit[name]
		slices.Sort(ids)
		unit := Unit{Name: name, Tasks: make([]Row, 0, len(ids))}
		for _, id := range ids {
			row := newRow(id, defs[id], st, opts.Graph)
			unit.Tasks = append(unit.Tasks, row)
			unit.Counts.add(row)
		}
		board.Units = append(board.Units, unit)
		board.Totals.merge(unit.Counts)
	}

	for _, id := range slices.Sorted(maps.Keys(st)) {
		if _, declared := defs[id]; declared {
			continue
		}
		row := newRow(id, Def{}, st, opts.Graph)
		board.Undeclared = append(board.Undeclared, row)
		board.Totals.add(row)
	}

	if opts.Audit {
		audit := NewAudit(opts.Graph, defs, st, opts.Events)
		board.Audit = &audit
	}
	return board
}

// unitOrder is the units to render: the ones the options named, in the order
// they were named and once each, then every other unit a definition names, in
// order. Nothing a definition names is left out, whatever the options say.
func unitOrder(wanted []string, present map[string][]string) []string {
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

// newRow builds one task's row. The zero Def is a task no definition
// declares, which the board keeps.
func newRow(id string, def Def, st map[string]State, g Graph) Row {
	state := st[id]
	row := Row{
		ID:       id,
		Title:    def.Title,
		Status:   g.Refine(id, st),
		Claimant: state.Claimant,
		Forced:   state.Forced,
		// Cloned, because the row travels to a caller that may keep it and
		// the state's own list is not the renderer's to lend out.
		ForcedOver: slices.Clone(state.ForcedOver),
		Defined:    def.ID != "",
	}
	if row.Status == StatusBlocked {
		row.BlockedOn = g.Unresolved(id, OpClaim, st)
	}
	return row
}

// add counts one row.
//
// A status with no field here panics rather than going uncounted. The stored
// statuses are frozen and Graph.Refine answers with one of them, so an
// unknown one is a defect in this package; the alternative is a Tasks count
// that does not equal the sum of the rest, which is a board that quietly
// loses a task -- the failure the whole design refuses.
func (c *Counts) add(r Row) {
	c.Tasks++
	if r.Forced {
		c.Forced++
	}
	switch r.Status {
	case statusUnregistered:
		c.Unregistered++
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
		panic(fmt.Sprintf("task: the board has no count for status %q, held by %s", r.Status, r.ID))
	}
}

// merge adds another set of counts to these.
func (c *Counts) merge(o Counts) {
	c.Tasks += o.Tasks
	c.Unregistered += o.Unregistered
	c.Draft += o.Draft
	c.Blocked += o.Blocked
	c.Ready += o.Ready
	c.InProgress += o.InProgress
	c.Shipped += o.Shipped
	c.Done += o.Done
	c.Forced += o.Forced
}

// AuditReport is the audit view: every close that was decided wholly or
// partly on something no command answered, and every override that still
// stands.
//
// This is the honest half of the design. Eight rounds of review failed to
// make a false "done" cost more than doing the work -- the closer supplies
// its own evidence and types its own actor (gate.go) -- so the design stopped
// claiming to prevent fabrication and settled for a record complete enough
// for a person to audit. An attestation is legal, because some obligations
// genuinely are judgments; what it is not is invisible.
type AuditReport struct {
	// Events is how many events the view was read from. It is reported so
	// that a view handed no log cannot read as a clean board: "nothing to
	// report" and "nothing was read" are different answers and look alike
	// without it.
	Events int `json:"events"`

	// Entries are the tasks the view names, in id order and once each. An
	// audit that found nothing carries an empty list, never no list.
	Entries []AuditEntry `json:"entries"`
}

// AuditEntry is one task the audit view names.
type AuditEntry struct {
	Task string `json:"task"`

	// Closes is every close of the task that any criterion's own command did
	// not answer, in the log's order.
	//
	// A close is still named here after the judgment it reached has been
	// withdrawn. The record is of what was done, not of what currently
	// stands: an entry that disappeared on a later event would be an
	// unwitnessed close nobody could audit afterwards.
	Closes []UnwitnessedClose `json:"unwitnessed_closes,omitempty"`

	// Overrides names every refusal an override on this task still overrides,
	// which is what the force bought and has not yet given back. A force
	// whose refusal has stopped holding has lapsed and is not named: lapsing
	// is what keeps the hatch from becoming the route (gate.go, Unlapsed).
	Overrides []string `json:"unlapsed_overrides,omitempty"`

	// Unnamed reports a force that quoted no refusal. Such a force can never
	// lapse, having named nothing that could stop holding, so it is the one
	// override that is permanent by construction and it is named on that
	// ground alone (fold.go, State.ForcedOver).
	Unnamed bool `json:"unnamed_force,omitempty"`
}

// UnwitnessedClose is one close that was decided wholly or partly on
// something no command answered.
//
// Partly is the operative word. A close answering nine criteria by
// attestation and one by a command is named here, and the one command does
// not vouch for the nine: a view that passed over such a close would let a
// single real command launder every judgment filed beside it, which is the
// laundering this view exists to prevent.
type UnwitnessedClose struct {
	// Kind is the event's: a close recorded against criteria, or one recorded
	// at adoption for work that was already finished by hand before the log
	// existed.
	Kind EventKind `json:"kind"`

	Actor  string `json:"actor,omitempty"`
	Reason string `json:"reason,omitempty"`

	// Unwitnessed is every obligation of the task that this close did not
	// answer with its own command, in the criteria's order, with the results
	// that name no criterion at all after them.
	//
	// It is derived from the criteria and not from the evidence, which is the
	// difference between this view and the close gate. A criterion with
	// nothing recorded against it is the most important row here, and a view
	// that walked the results would not have a row to put it on.
	Unwitnessed []UnwitnessedResult `json:"unwitnessed,omitempty"`

	// Criteria is how many obligations the definition that binds now states,
	// and Results how many results the close recorded, so that a reader can
	// weigh the one against the other. Criteria at zero is a close against no
	// obligations whatever: nothing could have witnessed it.
	Criteria int `json:"criteria"`
	Results  int `json:"results"`
}

// WitnessKind is why one obligation of a close counts as unwitnessed.
//
// The vocabulary is deliberately close to the close gate's refusal kinds
// (gate.go, RefusalKind) and deliberately not the same type: these values go
// into a report, while a RefusalKind is hashed into every Forced event that
// quotes it, and WitnessOther names something no gate refuses at all.
type WitnessKind string

const (
	// WitnessUncovered reports an obligation with nothing recorded against
	// it. It is the row that matters most in this view, and the one a view
	// derived from the evidence cannot produce: the missing result was never
	// a result.
	WitnessUncovered WitnessKind = "uncovered"

	// WitnessRepeated reports an obligation more than one result covers, so
	// that which of them answered it is not a question the record settles.
	WitnessRepeated WitnessKind = "repeated"

	// WitnessFailed reports the obligation's own command run and exited
	// non-zero. A command that failed is a witness that the obligation was
	// not met, which is not a witness that it was.
	WitnessFailed WitnessKind = "failed"

	// WitnessAttested reports an obligation settled by a statement rather
	// than a command. It is the legal case and the common one, and naming it
	// is this view's whole purpose.
	WitnessAttested WitnessKind = "attested"

	// WitnessOther reports a result that ran some command other than the
	// obligation's. `true` is evidence for nothing, and a reader scanning for
	// commands would otherwise take such a row for a checked criterion.
	WitnessOther WitnessKind = "other_command"

	// WitnessNothing reports a result that recorded neither a command nor a
	// statement, so nothing whatever was said about the obligation.
	WitnessNothing WitnessKind = "nothing_recorded"

	// WitnessStray reports a result filed against a position the criteria do
	// not have. It answers no obligation of this task, and dropping it would
	// hide evidence recorded against a criterion that does not exist.
	WitnessStray WitnessKind = "stray"
)

// UnwitnessedResult is one obligation of a close that its own command did not
// answer, or one result that answers no obligation at all.
type UnwitnessedResult struct {
	// Criterion is the position in the task's criteria list.
	Criterion int `json:"criterion"`

	// Obligation is the criterion's text, from the definition that binds
	// now. It is carried so that a reader sees what was vouched for rather
	// than a position in a list they would have to go and look up. It is
	// empty for a stray result, the criteria holding no such position.
	Obligation string `json:"obligation,omitempty"`

	// Why is what left the obligation unwitnessed.
	Why WitnessKind `json:"why"`

	// Attested is what the closer said it checked, and Ran the command the
	// result recorded where that command is not the obligation's own. Exit is
	// that command's exit code, for the one kind where it is the finding.
	Attested string   `json:"attested,omitempty"`
	Ran      []string `json:"ran,omitempty"`
	Exit     int      `json:"exit,omitempty"`
}

// NewAudit builds the audit view.
//
// Every task is named that was closed wholly or partly on something no
// command answered, and every task whose state rests on an override that has
// not lapsed. Both are legal; neither is silent.
//
// The criteria a close is judged against here are the definition's as they
// stand, because the event does not carry the list it read -- it pins it
// (gate.go, CriteriaPin), and a pin cannot be read back into commands. A
// criterion whose command has been rewritten since the close therefore reads
// as unwitnessed, which lists the close rather than dropping it, and that is
// the direction an audit should fail in.
func NewAudit(g Graph, defs map[string]Def, st map[string]State, events []Event) AuditReport {
	closes := make(map[string][]UnwitnessedClose)
	for i := range events {
		e := &events[i]
		if e.Task == "" || !closing(e.Kind) {
			continue
		}
		criteria := defs[e.Task].Criteria
		unwitnessed := unwitnessedResults(e.Evidence, criteria)
		// A close is passed over only when the definition states obligations
		// and every one of them was answered by its own command. A close
		// against no obligations at all is not that close: nothing could have
		// witnessed it, there being nothing to witness, and the migration
		// writes those in bulk.
		if len(criteria) > 0 && len(unwitnessed) == 0 {
			continue
		}
		closes[e.Task] = append(closes[e.Task], UnwitnessedClose{
			Kind:        e.Kind,
			Actor:       e.Actor,
			Reason:      e.Reason,
			Unwitnessed: unwitnessed,
			Criteria:    len(criteria),
			Results:     len(e.Evidence),
		})
	}

	named := make(map[string]struct{}, len(closes)+len(st))
	for id := range closes {
		named[id] = struct{}{}
	}
	for id, state := range st {
		if state.Forced {
			named[id] = struct{}{}
		}
	}

	report := AuditReport{Events: len(events), Entries: make([]AuditEntry, 0, len(named))}
	for _, id := range slices.Sorted(maps.Keys(named)) {
		entry := AuditEntry{
			Task:      id,
			Closes:    closes[id],
			Overrides: Unlapsed(g, defs, st, id),
			Unnamed:   st[id].Forced && len(st[id].ForcedOver) == 0,
		}
		if len(entry.Closes) == 0 && len(entry.Overrides) == 0 && !entry.Unnamed {
			continue
		}
		report.Entries = append(report.Entries, entry)
	}
	return report
}

// closing reports whether an event kind closes a task.
func closing(kind EventKind) bool { return kind == Done || kind == ClosedAtAdoption }

// unwitnessedResults lists every obligation of one close that the
// obligation's own command did not answer, in the criteria's order, followed
// by the results that answer no obligation at all.
//
// It walks the CRITERIA and not the evidence, and that is the whole of what
// separates this view from the close gate. The gate does enforce coverage --
// each criterion answered exactly once, and no failing command (gate.go,
// closingRefusals) -- but the closes this view exists for are precisely the
// ones that did not pass it: a forced close bypasses the gate by design, that
// being what a force is, and a ClosedAtAdoption event carries no evidence at
// all and is written in bulk by the migration. So coverage is re-derived here
// from the obligations, and an obligation with nothing recorded against it
// gets a row of its own rather than being absent for want of a result to hang
// it on.
func unwitnessedResults(evidence []Result, criteria []Criterion) []UnwitnessedResult {
	out := make([]UnwitnessedResult, 0, len(criteria))
	for i, c := range criteria {
		covering := coveringResults(evidence, i)
		switch {
		case len(covering) == 0:
			out = append(out, UnwitnessedResult{Criterion: i, Obligation: c.Text, Why: WitnessUncovered})
		case len(covering) > 1:
			out = append(out, UnwitnessedResult{Criterion: i, Obligation: c.Text, Why: WitnessRepeated})
		default:
			if why, unwitnessed := judge(*covering[0], c); unwitnessed {
				out = append(out, UnwitnessedResult{
					Criterion:  i,
					Obligation: c.Text,
					Why:        why,
					Attested:   covering[0].Attested,
					Ran:        other(*covering[0], c),
					Exit:       covering[0].ExitCode,
				})
			}
		}
	}
	for _, r := range evidence {
		if _, exists := criterionAt(criteria, r.Criterion); !exists {
			out = append(out, UnwitnessedResult{
				Criterion: r.Criterion,
				Why:       WitnessStray,
				Attested:  r.Attested,
				Ran:       slices.Clone(r.Command),
			})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// coveringResults are the results filed against one position of the criteria.
func coveringResults(evidence []Result, criterion int) []*Result {
	var out []*Result
	for i := range evidence {
		if evidence[i].Criterion == criterion {
			out = append(out, &evidence[i])
		}
	}
	return out
}

// judge says whether the one result covering an obligation witnessed it, and
// what left it unwitnessed when it did not.
//
// A witness is the obligation's OWN command, run to a zero exit. Taking any
// non-empty command would make `true` evidence for anything, which is a close
// nobody could tell from a checked one; and a command that failed is a
// witness that the obligation was not met, which is not a witness that it
// was. The gate refuses a failure on its own account (gate.go,
// RefusalFailed), but a forced close never reached that refusal, so this view
// reads the exit code itself rather than inheriting the gate's answer.
//
// An obligation no command settles is never witnessed, which is not a
// complaint about it: an attestation is legal, and reporting it is this
// view's whole purpose.
func judge(r Result, c Criterion) (WitnessKind, bool) {
	switch {
	case len(c.Command) > 0 && slices.Equal(r.Command, c.Command):
		if r.ExitCode != 0 {
			return WitnessFailed, true
		}
		return "", false
	case len(r.Command) > 0:
		return WitnessOther, true
	case r.Attested != "":
		return WitnessAttested, true
	default:
		return WitnessNothing, true
	}
}

// other is the command a result ran where that command is not the
// obligation's own, which is the only case in which carrying it tells a
// reader anything.
func other(r Result, c Criterion) []string {
	if slices.Equal(r.Command, c.Command) {
		return nil
	}
	return slices.Clone(r.Command)
}

// The flood bar's glyphs and widths, kept from the Python bar this rendering
// replaces so that the owner's familiar output survives the move.
const (
	glyphDone    = "█" // a full block: accepted
	glyphShipped = "▒" // a medium shade: merged and unaccepted
	glyphOpen    = "░" // a light shade: not merged
	totalWidth   = 40
	unitWidth    = 30
)

// The bands of the bar are three, because the glyphs are three, and this is
// which four statuses they carry.
//
// `done` and `shipped` each get a band of their own, and everything else
// shares the third. That is the only safe way to spend three glyphs on four
// interesting states: merging `shipped` into any other band is precisely the
// confusion this tool was built to end -- in the records it replaces, merged
// and unaccepted work looked identical to work in progress, and 18 finished
// tasks sat unaccepted with nothing saying so. Work in progress is named by
// the count beside each bar instead, which is where the Python bar put it.
func glyphFor(s Status) string {
	switch s {
	case StatusDone:
		return glyphDone
	case StatusShipped:
		return glyphShipped
	default:
		return glyphOpen
	}
}

// writeBoard renders the board for a person: the flood bar, a row per unit, a
// legend, the merged and unaccepted work gathered on its own, the board
// itself, and the audit view when it was asked for.
//
// Everything goes through one bufio.Writer, whose first write error is sticky
// and is what Flush reports, so a short write is reported once rather than
// after every line.
func writeBoard(w io.Writer, b Board) error {
	out := bufio.NewWriter(w)
	fmt.Fprintf(out, "board  %s  %s\n\n", bar(b.Totals, totalWidth), summary(b.Totals))
	writeUnitRows(out, b)
	fmt.Fprintf(out, "\n  %s accepted   %s merged and unaccepted   %s not merged\n\n",
		glyphDone, glyphShipped, glyphOpen)
	writeUnaccepted(out, b)
	writeRows(out, b)
	if b.Audit != nil {
		writeAudit(out, *b.Audit)
	}
	return out.Flush()
}

// writeUnitRows renders one bar per unit, the units with no definitions
// included: a row saying 0/0 is a unit somebody has to fill, and a row that
// is not there is a board smaller than it claims to be.
func writeUnitRows(out io.Writer, b Board) {
	width := len("undeclared")
	for _, unit := range b.Units {
		width = max(width, len(escaped(unit.Name)))
	}
	for _, unit := range b.Units {
		fmt.Fprintf(out, "  %-*s  %s  %s\n", width, escaped(unit.Name),
			bar(unit.Counts, unitWidth), tally(unit.Counts))
	}
	if len(b.Undeclared) > 0 {
		var counts Counts
		for i := range b.Undeclared {
			counts.add(b.Undeclared[i])
		}
		fmt.Fprintf(out, "  %-*s  %s  %s\n", width, "undeclared",
			bar(counts, unitWidth), tally(counts))
	}
}

// writeUnaccepted gathers every merged, unaccepted task in one block. It is
// the one thing on this board that nothing but a close will clear, and the
// reason the board exists at all, so it is named here as well as counted in
// the bar and listed in its unit.
func writeUnaccepted(out io.Writer, b Board) {
	var rows []*Row
	for row := range everyRow(b) {
		if row.Status == StatusShipped {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return
	}
	fmt.Fprintf(out, "merged and unaccepted (%d)\n", len(rows))
	width := 0
	for _, row := range rows {
		width = max(width, len(escaped(row.ID)))
	}
	for _, row := range rows {
		fmt.Fprintf(out, "  %-*s  %s\n", width, escaped(row.ID),
			escaped(strings.TrimSpace(row.Claimant+"  "+row.Title)))
	}
	fmt.Fprintln(out)
}

// writeRows renders the board itself: every unit, every task, and the tasks
// no definition declares.
func writeRows(out io.Writer, b Board) {
	ids, titles := 0, 0
	for row := range everyRow(b) {
		ids = max(ids, len(escaped(row.ID)))
		titles = max(titles, min(titleWidth, len(escaped(row.Title))))
	}
	for _, unit := range b.Units {
		fmt.Fprintf(out, "%s\n", escaped(unit.Name))
		if len(unit.Tasks) == 0 {
			fmt.Fprintf(out, "  (no definitions)\n\n")
			continue
		}
		for i := range unit.Tasks {
			writeRow(out, &unit.Tasks[i], ids, titles)
		}
		fmt.Fprintln(out)
	}
	if len(b.Undeclared) > 0 {
		fmt.Fprintf(out, "tasks the log holds that no definition declares\n")
		for i := range b.Undeclared {
			writeRow(out, &b.Undeclared[i], ids, titles)
		}
		fmt.Fprintln(out)
	}
}

// everyRow iterates every row of the board, the undeclared ones included, so
// that a measurement or a filter is written once rather than per group.
func everyRow(b Board) iter.Seq[*Row] {
	return func(yield func(*Row) bool) {
		for i := range b.Units {
			for j := range b.Units[i].Tasks {
				if !yield(&b.Units[i].Tasks[j]) {
					return
				}
			}
		}
		for i := range b.Undeclared {
			if !yield(&b.Undeclared[i]) {
				return
			}
		}
	}
}

const (
	// statusWidth is the status column, wide enough for the longest stored
	// value and for the label the zero status is rendered under.
	statusWidth = len("unregistered")

	// titleWidth caps the title column. The notes are the right-hand column
	// and a reader scans them down the page, so the titles are padded to line
	// them up; the cap is what keeps one long plan heading from pushing every
	// note off the terminal, at the price of pushing its own.
	titleWidth = 48
)

// writeRow renders one task: its band's glyph, its id, the status the state
// reports, the title, and what the status turns on.
func writeRow(out io.Writer, row *Row, ids, titles int) {
	line := fmt.Sprintf("  %s %-*s  %-*s  %-*s  %s",
		glyphFor(row.Status), ids, escaped(row.ID), statusWidth, statusText(row.Status),
		titles, escaped(row.Title), escaped(note(row)))
	fmt.Fprintln(out, strings.TrimRight(line, " "))
}

// statusText renders a status for the status column. Every value is the one
// the JSON form carries, so the two renderings cannot be read as disagreeing;
// the exception is the zero status, which has no stored spelling and is a
// fact about the log rather than a state a task reaches (fold.go, Status).
func statusText(s Status) string {
	if s == statusUnregistered {
		return "unregistered"
	}
	return string(s)
}

// note is what a row's status turns on: who holds the work, what holds it,
// that nobody has accepted it, and whether it rests on an override.
//
// The shipped note is the point of the whole rendering. Its row already
// carries a band of its own and the word `shipped`; saying outright that
// nobody has accepted it is the third distinction, because a reader must
// never have to work out which of `shipped` and `in_progress` is the one
// waiting on them.
func note(row *Row) string {
	var parts []string
	switch row.Status {
	case StatusShipped:
		parts = append(parts, "merged, unaccepted")
	case StatusInProgress:
		parts = append(parts, row.Claimant)
	case StatusBlocked:
		parts = append(parts, "waits on "+strings.Join(row.BlockedOn, " "))
	case statusUnregistered, StatusDraft, StatusReady, StatusDone:
	}
	if row.Forced {
		parts = append(parts, "!forced")
	}
	if !row.Defined {
		parts = append(parts, "no definition")
	}
	return strings.Join(parts, "  ")
}

// writeAudit renders the audit view.
//
// Every string here but the kinds and the counts was typed by whoever wrote
// the event, so all of them go through escaped: see escaped, and note that a
// forged line in THIS view would be a bypass of the audit with extra steps.
func writeAudit(out io.Writer, a AuditReport) {
	fmt.Fprintf(out, "audit  read from %s\n", plural(a.Events, "event", "events"))
	if len(a.Entries) == 0 {
		fmt.Fprintf(out, "  nothing: every close was answered by its criteria's own commands, and no override still stands\n")
		return
	}
	for _, entry := range a.Entries {
		fmt.Fprintf(out, "  %s\n", escaped(entry.Task))
		for _, c := range entry.Closes {
			fmt.Fprintf(out, "    %s by %s, %s\n", c.Kind, escaped(claimantName(c.Actor)), evidenceText(c))
			if c.Reason != "" {
				fmt.Fprintf(out, "      reason: %s\n", escaped(c.Reason))
			}
			for _, r := range c.Unwitnessed {
				fmt.Fprintf(out, "      criterion %d: %s\n", r.Criterion, escaped(obligationText(r)))
				fmt.Fprintf(out, "        %s\n", escaped(offeredText(r)))
			}
		}
		for _, name := range entry.Overrides {
			fmt.Fprintf(out, "    still overrides: %s\n", escaped(name))
		}
		if entry.Unnamed {
			fmt.Fprintf(out, "    forced over no named refusal, so the override can never lapse\n")
		}
	}
}

// evidenceText weighs what the close had to answer against what it recorded.
// It states the two counts and leaves the findings to the rows, so that a
// stray result cannot make it report more unwitnessed obligations than the
// task has.
func evidenceText(c UnwitnessedClose) string {
	if c.Criteria == 0 {
		return "against no criteria at all, so nothing could have witnessed it"
	}
	results := "no results"
	if c.Results > 0 {
		results = plural(c.Results, "result", "results")
	}
	return fmt.Sprintf("%s, %s recorded", plural(c.Criteria, "criterion", "criteria"), results)
}

// obligationText names what the criterion asked for.
func obligationText(r UnwitnessedResult) string {
	if r.Obligation == "" {
		return "(the criteria hold no such position)"
	}
	return r.Obligation
}

// offeredText names what left the obligation unwitnessed, in the words a
// person reads rather than the stored kind.
func offeredText(r UnwitnessedResult) string {
	switch r.Why {
	case WitnessUncovered:
		return "uncovered: nothing whatever was recorded against it"
	case WitnessRepeated:
		return "repeated: more than one result covers it, so nothing says which answered it"
	case WitnessFailed:
		return fmt.Sprintf("failed: its own command exited %d", r.Exit)
	case WitnessOther:
		return "ran instead: " + strings.Join(r.Ran, " ")
	case WitnessAttested:
		return "attested: " + r.Attested
	case WitnessNothing:
		return "nothing recorded: the result carries neither a command nor a statement"
	case WitnessStray:
		return "stray: a result names this position and the criteria do not have it"
	default:
		panic(fmt.Sprintf("task: the audit view cannot say what %q means", r.Why))
	}
}

// escaped is how every string the log or the tracked repository supplied
// reaches the terminal.
//
// The log is written by the agents and the definitions are files in a
// repository: a reason, an attestation, a title and an id are all free-form
// text somebody typed. A newline in one would forge a line of this
// rendering, and an ANSI escape would rewrite the lines above it -- and a
// board a reader cannot trust the lines of is the hand-kept board this tool
// replaces. So every character a terminal acts on rather than prints is
// replaced by the escape that names it, which says what was there without
// doing it.
//
// The JSON form needs none of this: an encoder escapes its own strings, and
// a consumer of it is not a terminal.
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
		// is not UTF-8 at all, and the byte itself is what goes in the
		// output. Writing U+FFFD in its place would delete the evidence of
		// what was there, and a genuine U+FFFD decodes three bytes wide and
		// passes through as itself.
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

// plural counts a thing in the sentence a person reads. Both forms are given,
// because not every noun this rendering counts takes a plain -s.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// bar floods one bar: accepted, then merged and unaccepted, then the rest.
//
// The arithmetic is the Python bar's, in integers: each band is rounded to
// the nearest glyph and the second is capped so that the two together never
// overrun the width. A board with no tasks floods to nothing rather than
// dividing by zero.
func bar(c Counts, width int) string {
	if c.Tasks == 0 {
		return strings.Repeat(glyphOpen, width)
	}
	done := rounded(width*c.Done, c.Tasks)
	shipped := min(width-done, max(0, rounded(width*(c.Done+c.Shipped), c.Tasks)-done))
	return strings.Repeat(glyphDone, done) +
		strings.Repeat(glyphShipped, shipped) +
		strings.Repeat(glyphOpen, width-done-shipped)
}

// rounded divides, to the nearest whole number. Both arguments are counts, so
// neither is negative and half rounds up.
func rounded(num, den int) int { return (2*num + den) / (2 * den) }

// summary is the headline's counts: what has been accepted, what has merged
// and is waiting on a close, and what is being worked on.
func summary(c Counts) string {
	return fmt.Sprintf("%d of %d accepted (%d%%), %d merged and unaccepted, %d in progress",
		c.Done, c.Tasks, rounded(100*c.Done, max(1, c.Tasks)), c.Shipped, c.InProgress)
}

// tally is a unit row's counts: the fraction accepted, then what the bar's
// third band does not distinguish.
func tally(c Counts) string {
	line := fmt.Sprintf("%d/%d", c.Done, c.Tasks)
	if c.Tasks == 0 {
		return line + "  no definitions"
	}
	if c.Shipped > 0 {
		line += fmt.Sprintf("  +%d unaccepted", c.Shipped)
	}
	if c.InProgress > 0 {
		line += fmt.Sprintf("  +%d in progress", c.InProgress)
	}
	return line
}
