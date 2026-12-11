package task_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// The units the specs render, in the order they ask for. "C: lifecycle" holds
// no definition at all, which is the unit whose row has to survive.
const (
	unitFloor     = "F: floor"
	unitVersion   = "V: versioning"
	unitLifecycle = "C: lifecycle"
)

// The glyphs the owner's Python bar used. They are written here as literals
// rather than read from the package, so that a change to the constants fails a
// spec instead of agreeing with itself.
const (
	glyphAccepted = "\u2588"
	glyphShipped  = "\u2592"
	glyphOpen     = "\u2591"
)

// checked is a criterion a command settles, so that a definition carrying it
// is one Refine can report ready for.
func checked() []task.Criterion {
	return []task.Criterion{{Text: "make check is green", Command: []string{"make", "check"}}}
}

// judged is checked plus an obligation no command can settle, which is the
// pair a close can answer half of.
func judged() []task.Criterion {
	return append(checked(), task.Criterion{Text: "the admin API's version is the one the design names"})
}

// boardDefs is the definitions every spec below renders: one unit holding a
// task in each status a reader can meet, and a second unit holding one.
func boardDefs() map[string]task.Def {
	return map[string]task.Def{
		"F10": {ID: "F10", Title: "Lower the librados floor", Unit: unitFloor, Criteria: checked()},
		"F11": {ID: "F11", Title: "Build the builder image", Unit: unitFloor, Criteria: checked()},
		"F12": {ID: "F12", Title: "Pin the go-ceph fork", Unit: unitFloor, Criteria: judged()},
		"F13": {ID: "F13", Title: "Add the ledger check", Unit: unitFloor, Criteria: checked()},
		"F14": {
			ID: "F14", Title: "Wire the workflow", Unit: unitFloor, Criteria: checked(),
			Blockers: []task.Blocker{{Task: "F13", On: task.OpClaim, Rel: task.ReleaseDone}},
		},
		"F15": {ID: "F15", Title: "Decide the retention window", Unit: unitFloor},
		"V21": {ID: "V21", Title: "Version the admin API", Unit: unitVersion, Criteria: judged()},
	}
}

// boardStates is what the log says about boardDefs: F11 merged and unaccepted
// beside F12 still in progress, which is the pair the whole rendering is for.
func boardStates() map[string]task.State {
	return map[string]task.State{
		"F10": {Status: task.StatusDone, Claimant: "jhoblitt"},
		"F11": {Status: task.StatusShipped, Claimant: "jhoblitt"},
		"F12": {Status: task.StatusInProgress, Claimant: "jhoblitt"},
		"F13": {Status: task.StatusDraft},
		"F14": {Status: task.StatusDraft},
		"F15": {Status: task.StatusDraft},
		"V21": {Status: task.StatusDone, Claimant: "jhoblitt", Forced: true, ForcedOver: []string{"close:criteria"}},
	}
}

// blockerGraph is the graph the rendering refines status against; the
// findings a build reports are graph_test.go's business.
func blockerGraph(defs map[string]task.Def) task.Graph {
	g, _ := graphOf(defs)
	return g
}

// renderOpts is the options the specs render with, naming the units so that
// one holding no definitions still has a row.
func renderOpts(format task.Format, defs map[string]task.Def) task.RenderOpts {
	return task.RenderOpts{
		Format: format,
		Units:  []string{unitFloor, unitVersion, unitLifecycle},
		Graph:  blockerGraph(defs),
	}
}

// human renders the board a person reads.
func human(defs map[string]task.Def, st map[string]task.State, opts task.RenderOpts) string {
	var buf bytes.Buffer
	Expect(task.Render(&buf, defs, st, opts)).To(Succeed())
	return buf.String()
}

// lineFor returns the board row of one task: the line whose second field is
// the id, the first being the row's glyph. Matching the whole field and the
// column keeps the F13 named as F14's blocker from answering for F13's own
// row.
func lineFor(out, id string) string {
	var found []string
	for line := range strings.SplitSeq(out, "\n") {
		if fields := strings.Fields(line); len(fields) > 1 && fields[1] == id {
			found = append(found, line)
		}
	}
	Expect(found).To(HaveLen(1), "the board holds exactly one row for %s:\n%s", id, out)
	return found[0]
}

// lineWith returns the first line of out holding s.
func lineWith(out, s string) string {
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, s) {
			return line
		}
	}
	Fail("no line of the rendering holds " + s + ":\n" + out)
	return ""
}

// unitRow returns a unit's line of the flood bar, which is the line naming
// the unit that carries a bar.
func unitRow(out, unit string) string {
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, unit) && barOf(line) != "" {
			return line
		}
	}
	Fail("the flood bar holds no row for " + unit + ":\n" + out)
	return ""
}

// barOf returns the bar glyphs of a line, which is the whole of what a spec
// about the bar reads.
func barOf(line string) string {
	var bar strings.Builder
	for _, r := range line {
		switch string(r) {
		case glyphAccepted, glyphShipped, glyphOpen:
			bar.WriteRune(r)
		}
	}
	return bar.String()
}

// blockOf returns the lines from the one whose own text is head up to the
// next blank line, which is how the specs read one block of the rendering.
func blockOf(out, head string) string {
	lines := strings.Split(out, "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == head {
			start = i
			break
		}
	}
	Expect(start).NotTo(Equal(-1), "the rendering holds a block headed %q:\n%s", head, out)
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			end = i
			break
		}
	}
	return strings.Join(lines[start:end], "\n")
}

// headline is the rendering's first line: the whole board's bar and counts.
func headline(out string) string { return strings.SplitN(out, "\n", 2)[0] }

var _ = Describe("Render", func() {
	var (
		defs map[string]task.Def
		st   map[string]task.State
	)

	BeforeEach(func() {
		defs = boardDefs()
		st = boardStates()
	})

	It("refuses a format it does not write", func() {
		var buf bytes.Buffer
		Expect(task.Render(&buf, defs, st, task.RenderOpts{Format: "yaml"})).To(
			MatchError(ContainSubstring("yaml")))
	})

	It("refuses the zero format rather than guessing one", func() {
		var buf bytes.Buffer
		Expect(task.Render(&buf, defs, st, task.RenderOpts{})).NotTo(Succeed())
	})

	Describe("the human rendering", func() {
		var out string

		BeforeEach(func() {
			out = human(defs, st, renderOpts(task.FormatHuman, defs))
		})

		// This is the whole point of the tool: in the records it replaces,
		// merged-but-unaccepted work looked identical to work in progress,
		// and 18 finished tasks sat unaccepted with nothing saying so.
		Describe("telling shipped from in progress", func() {
			It("gives the two rows different glyphs", func() {
				Expect(barOf(lineFor(out, "F11"))).To(Equal(glyphShipped))
				Expect(barOf(lineFor(out, "F12"))).To(Equal(glyphOpen))
			})

			It("gives the two rows different status words", func() {
				Expect(lineFor(out, "F11")).To(ContainSubstring("shipped"))
				Expect(lineFor(out, "F11")).NotTo(ContainSubstring("in_progress"))
				Expect(lineFor(out, "F12")).To(ContainSubstring("in_progress"))
				Expect(lineFor(out, "F12")).NotTo(ContainSubstring("shipped"))
			})

			It("says on the shipped row that nobody has accepted it", func() {
				Expect(lineFor(out, "F11")).To(ContainSubstring("unaccepted"))
				Expect(lineFor(out, "F12")).NotTo(ContainSubstring("unaccepted"))
			})

			It("names every merged, unaccepted task in a block of its own", func() {
				block := blockOf(out, "merged and unaccepted (1)")
				Expect(block).To(ContainSubstring("F11"))
				Expect(block).NotTo(ContainSubstring("F12"))
			})

			It("counts the two apart in the headline", func() {
				Expect(headline(out)).To(ContainSubstring("1 merged and unaccepted"))
				Expect(headline(out)).To(ContainSubstring("1 in progress"))
			})
		})

		Describe("the flood bar", func() {
			It("keeps the owner's three glyphs and no others", func() {
				bar := barOf(unitRow(out, unitVersion))
				Expect(bar).NotTo(BeEmpty())
				Expect(strings.Trim(bar, glyphAccepted+glyphShipped+glyphOpen)).To(BeEmpty())
			})

			It("floods one unit's bar in the proportions of its tasks", func() {
				// F: floor holds six tasks, one accepted and one merged and
				// unaccepted, over a bar thirty glyphs wide.
				Expect(barOf(unitRow(out, unitFloor))).To(Equal(
					strings.Repeat(glyphAccepted, 5) +
						strings.Repeat(glyphShipped, 5) +
						strings.Repeat(glyphOpen, 20)))
			})

			It("floods the headline bar over every unit", func() {
				// Seven tasks, two accepted and one merged and unaccepted,
				// over a bar forty glyphs wide.
				Expect(barOf(headline(out))).To(Equal(
					strings.Repeat(glyphAccepted, 11) +
						strings.Repeat(glyphShipped, 6) +
						strings.Repeat(glyphOpen, 23)))
			})

			It("explains each glyph in a legend", func() {
				legend := lineWith(out, glyphAccepted+" accepted")
				Expect(legend).To(ContainSubstring(glyphShipped + " merged and unaccepted"))
				Expect(legend).To(ContainSubstring(glyphOpen + " not merged"))
			})
		})

		Describe("a unit with no definitions", func() {
			It("gives it a row rather than shrinking the board", func() {
				Expect(unitRow(out, unitLifecycle)).To(ContainSubstring("0/0"))
			})

			It("floods its bar with nothing at all", func() {
				Expect(barOf(unitRow(out, unitLifecycle))).To(Equal(strings.Repeat(glyphOpen, 30)))
			})

			It("heads its block on the board and says it is empty", func() {
				Expect(blockOf(out, unitLifecycle)).To(ContainSubstring("no definitions"))
			})
		})

		It("marks a forced state", func() {
			Expect(lineFor(out, "V21")).To(ContainSubstring("forced"))
			Expect(lineFor(out, "F10")).NotTo(ContainSubstring("forced"))
		})

		It("names what holds a blocked task", func() {
			Expect(lineFor(out, "F14")).To(ContainSubstring("blocked"))
			Expect(lineFor(out, "F14")).To(ContainSubstring("F13"))
		})

		It("names the claimant of work in progress", func() {
			Expect(lineFor(out, "F12")).To(ContainSubstring("jhoblitt"))
		})

		It("gives every task a row, with its title", func() {
			for id, def := range boardDefs() {
				Expect(lineFor(out, id)).To(ContainSubstring(def.Title), "the row of %s", id)
			}
		})

		It("keeps a task the log holds that no definition declares", func() {
			st["X99"] = task.State{Status: task.StatusInProgress, Claimant: "jhoblitt"}
			out = human(defs, st, renderOpts(task.FormatHuman, defs))
			Expect(lineFor(out, "X99")).To(ContainSubstring("in_progress"))
			Expect(headline(out)).To(ContainSubstring("of 8"))
		})

		It("escapes an id the log supplied rather than printing it", func() {
			st["X\n9\x1b[2K9"] = task.State{Status: task.StatusInProgress, Claimant: "jhoblitt"}
			out = human(defs, st, renderOpts(task.FormatHuman, defs))
			Expect(out).NotTo(ContainSubstring("\x1b"))
			Expect(out).To(ContainSubstring(`X\n9\x1b[2K9`))
		})

		It("names a task the log has never registered", func() {
			out = human(defs, map[string]task.State{}, renderOpts(task.FormatHuman, defs))
			Expect(lineFor(out, "F10")).To(ContainSubstring("unregistered"))
		})

		It("renders an empty board rather than nothing", func() {
			out = human(nil, nil, renderOpts(task.FormatHuman, nil))
			Expect(headline(out)).To(ContainSubstring("0 of 0"))
			Expect(unitRow(out, unitFloor)).To(ContainSubstring("0/0"))
		})

		It("renders a unit no option named, after the ones that were", func() {
			defs["Z1"] = task.Def{ID: "Z1", Title: "Something else", Unit: "Z: later"}
			out = human(defs, st, renderOpts(task.FormatHuman, defs))
			Expect(lineFor(out, "Z1")).To(ContainSubstring("Something else"))
			Expect(strings.Index(out, "Z: later")).To(BeNumerically(">", strings.Index(out, unitLifecycle)))
		})
	})

	Describe("the JSON rendering", func() {
		var opts task.RenderOpts

		BeforeEach(func() {
			opts = renderOpts(task.FormatJSON, defs)
		})

		It("round-trips into the board it rendered", func() {
			var buf bytes.Buffer
			Expect(task.Render(&buf, defs, st, opts)).To(Succeed())
			var read task.Board
			Expect(json.Unmarshal(buf.Bytes(), &read)).To(Succeed())
			Expect(read).To(Equal(task.NewBoard(defs, st, opts)))
		})

		It("round-trips the audit view too", func() {
			opts.Audit = true
			opts.Events = auditLog()
			var buf bytes.Buffer
			Expect(task.Render(&buf, defs, st, opts)).To(Succeed())
			var read task.Board
			Expect(json.Unmarshal(buf.Bytes(), &read)).To(Succeed())
			Expect(read).To(Equal(task.NewBoard(defs, st, opts)))
		})

		It("re-encodes to the bytes it emitted", func() {
			var buf bytes.Buffer
			Expect(task.Render(&buf, defs, st, opts)).To(Succeed())
			var read task.Board
			Expect(json.Unmarshal(buf.Bytes(), &read)).To(Succeed())
			again, err := json.MarshalIndent(read, "", "  ")
			Expect(err).NotTo(HaveOccurred())
			Expect(string(again) + "\n").To(Equal(buf.String()))
		})

		It("keeps shipped and in progress as different stored values", func() {
			rendered := task.NewBoard(defs, st, opts)
			Expect(rowOf(rendered, "F11").Status).To(Equal(task.StatusShipped))
			Expect(rowOf(rendered, "F12").Status).To(Equal(task.StatusInProgress))
			Expect(rendered.Totals.Shipped).To(Equal(1))
			Expect(rendered.Totals.InProgress).To(Equal(1))
		})

		It("marks a forced state and names what it overrode", func() {
			rendered := task.NewBoard(defs, st, opts)
			Expect(rowOf(rendered, "V21").Forced).To(BeTrue())
			Expect(rowOf(rendered, "V21").ForcedOver).To(Equal([]string{"close:criteria"}))
			Expect(rowOf(rendered, "F10").Forced).To(BeFalse())
			Expect(rendered.Totals.Forced).To(Equal(1))
		})

		It("keeps a unit with no definitions", func() {
			Expect(unitOf(task.NewBoard(defs, st, opts), unitLifecycle).Tasks).To(BeEmpty())
			Expect(unitOf(task.NewBoard(defs, st, opts), unitLifecycle).Counts.Tasks).To(Equal(0))
		})

		It("counts every task of every unit in the totals", func() {
			st["X99"] = task.State{Status: task.StatusDone}
			rendered := task.NewBoard(defs, st, opts)
			var summed int
			for _, unit := range rendered.Units {
				summed += unit.Counts.Tasks
			}
			Expect(summed).To(Equal(len(defs)))
			Expect(rendered.Totals.Tasks).To(Equal(len(defs) + 1))
			Expect(rendered.Undeclared).To(HaveLen(1))
		})

		It("refuses to under-count a status it has no field for", func() {
			st["X99"] = task.State{Status: task.Status("nonsense")}
			Expect(func() { task.NewBoard(defs, st, opts) }).To(PanicWith(ContainSubstring("nonsense")))
		})
	})

	// The fold's rows key on status and kind alone, so a claim given up on a
	// task that had already shipped folds to Ready and the board reports
	// `ready`. The renderer shows what the state says: a second opinion about
	// status here is how two records start disagreeing, which is the failure
	// this tool exists to end. Deriving shipments from merged pull requests
	// heals it at the source.
	Describe("a status the renderer will not correct", func() {
		var shipped map[string]task.State

		BeforeEach(func() {
			shipped = task.Fold([]task.Event{
				{Task: "V21", Kind: task.Registered},
				{Task: "V21", Kind: task.Claimed, Actor: "jhoblitt"},
				{Task: "V21", Kind: task.Shipped},
				{Task: "V21", Kind: task.Claimed, Actor: "jhoblitt"},
				{Task: "V21", Kind: task.Retracted},
			})
		})

		It("reports the ready the fold reached, not the shipment behind it", func() {
			Expect(shipped["V21"].Status).To(Equal(task.StatusReady))
			rendered := task.NewBoard(defs, shipped, renderOpts(task.FormatJSON, defs))
			Expect(rowOf(rendered, "V21").Status).To(Equal(task.StatusReady))
		})

		It("renders it as ready for a person too", func() {
			out := human(defs, shipped, renderOpts(task.FormatHuman, defs))
			Expect(lineFor(out, "V21")).To(ContainSubstring("ready"))
			Expect(lineFor(out, "V21")).NotTo(ContainSubstring("shipped"))
		})
	})
})

// rowOf returns the row of one task, wherever on the board it sits.
func rowOf(b task.Board, id string) task.Row {
	for _, unit := range b.Units {
		for _, row := range unit.Tasks {
			if row.ID == id {
				return row
			}
		}
	}
	for _, row := range b.Undeclared {
		if row.ID == id {
			return row
		}
	}
	Fail("the board holds no row for " + id)
	return task.Row{}
}

// unitOf returns one unit of the board.
func unitOf(b task.Board, name string) task.Unit {
	for _, unit := range b.Units {
		if unit.Name == name {
			return unit
		}
	}
	Fail("the board holds no unit named " + name)
	return task.Unit{}
}

// auditLog holds every shape the audit view reports and one it must not: a
// close a command answered, a close answered by attestations alone, and a
// close recorded at adoption with no evidence at all.
func auditLog() []task.Event {
	return []task.Event{
		{Kind: task.Adoption},
		{Task: "F10", Kind: task.Registered},
		{Task: "F10", Kind: task.Claimed, Actor: "jhoblitt"},
		{
			Task: "F10", Kind: task.Done, Actor: "jhoblitt",
			Evidence: []task.Result{{Command: []string{"make", "check"}, Tree: "abc123"}},
		},
		{Task: "V21", Kind: task.Registered},
		{Task: "V21", Kind: task.Claimed, Actor: "jhoblitt"},
		{
			Task: "V21", Kind: task.Done, Actor: "jhoblitt", Reason: "the criteria are judgments",
			Evidence: []task.Result{
				{Attested: "the design records the decision"},
				{Criterion: 1, Attested: "read against radosgw by hand"},
			},
		},
		{Task: "F11", Kind: task.ClosedAtAdoption, Actor: "jhoblitt", Reason: "closed by hand before the log existed"},
		{Task: "F12", Kind: task.Registered},
		{Task: "F12", Kind: task.Claimed, Actor: "jhoblitt"},
		{
			Task: "F12", Kind: task.Done, Actor: "jhoblitt",
			Evidence: []task.Result{
				{Command: []string{"make", "check"}, Tree: "abc123"},
				{Criterion: 1, Attested: "the version matches the design"},
			},
		},
	}
}

// The audit view is the honest half of the design: the gates cannot stop a
// determined fabricator, so every close with no witnessed result and every
// override that still stands is named in the record, permanently.
var _ = Describe("NewAudit", func() {
	var (
		defs   map[string]task.Def
		st     map[string]task.State
		events []task.Event
	)

	BeforeEach(func() {
		defs = boardDefs()
		events = auditLog()
		st = task.Fold(events)
	})

	Describe("a close with no witnessed result", func() {
		It("names a close answered by attestations alone", func() {
			entry := entryOf(task.NewAudit(blockerGraph(defs), defs, st, events), "V21")
			Expect(entry.Closes).To(HaveLen(1))
			Expect(entry.Closes[0].Kind).To(Equal(task.Done))
			Expect(entry.Closes[0].Actor).To(Equal("jhoblitt"))
			Expect(entry.Closes[0].Results).To(Equal(2))
			Expect(entry.Closes[0].Criteria).To(Equal(2))
			Expect(entry.Closes[0].Unwitnessed).To(Equal([]task.UnwitnessedResult{
				{
					Criterion: 0, Obligation: "make check is green",
					Why: task.WitnessAttested, Attested: "the design records the decision",
				},
				{
					Criterion: 1, Obligation: "the admin API's version is the one the design names",
					Why: task.WitnessAttested, Attested: "read against radosgw by hand",
				},
			}))
		})

		// A close answering one criterion with a command and the rest with
		// judgments is the shape a view keying on "any witness at all" drops
		// whole: one real command would launder every attestation filed
		// beside it, which is the laundering this view exists to prevent.
		It("names a close only partly answered by a command, and which part", func() {
			entry := entryOf(task.NewAudit(blockerGraph(defs), defs, st, events), "F12")
			Expect(entry.Closes).To(HaveLen(1))
			Expect(entry.Closes[0].Results).To(Equal(2))
			Expect(entry.Closes[0].Unwitnessed).To(Equal([]task.UnwitnessedResult{{
				Criterion:  1,
				Obligation: "the admin API's version is the one the design names",
				Why:        task.WitnessAttested,
				Attested:   "the version matches the design",
			}}))
		})

		It("names a close whose result ran some command of its own", func() {
			events = append(events, task.Event{
				Task: "F13", Kind: task.Done, Actor: "jhoblitt",
				Evidence: []task.Result{{Command: []string{"true"}, Tree: "abc123"}},
			})
			entry := entryOf(task.NewAudit(blockerGraph(defs), defs, task.Fold(events), events), "F13")
			Expect(entry.Closes[0].Unwitnessed).To(Equal([]task.UnwitnessedResult{{
				Criterion:  0,
				Obligation: "make check is green",
				Why:        task.WitnessOther,
				Ran:        []string{"true"},
			}}))
		})

		It("names a result filed against a criterion that does not exist", func() {
			events = append(events, task.Event{
				Task: "F13", Kind: task.Done, Actor: "jhoblitt",
				Evidence: []task.Result{{Criterion: 7, Attested: "near enough"}},
			})
			entry := entryOf(task.NewAudit(blockerGraph(defs), defs, task.Fold(events), events), "F13")
			Expect(entry.Closes[0].Unwitnessed).To(Equal([]task.UnwitnessedResult{
				{Criterion: 0, Obligation: "make check is green", Why: task.WitnessUncovered},
				{Criterion: 7, Why: task.WitnessStray, Attested: "near enough"},
			}))
		})

		// The gate does enforce coverage, and the closes this view exists for
		// are the ones that did not pass it: a force bypasses the gate by
		// design, and a ClosedAtAdoption event carries no evidence at all. So
		// coverage is re-derived from the obligations here, and an obligation
		// nothing was recorded against gets a row rather than being absent
		// for want of a result to hang it on.
		It("names an obligation the close recorded nothing against", func() {
			events = append(events, task.Event{
				Task: "F12", Kind: task.Done, Actor: "jhoblitt",
				Evidence: []task.Result{{Command: []string{"make", "check"}, Tree: "abc123"}},
			})
			entry := entryOf(task.NewAudit(blockerGraph(defs), defs, task.Fold(events), events), "F12")
			Expect(entry.Closes).To(HaveLen(2))
			Expect(entry.Closes[1].Criteria).To(Equal(2))
			Expect(entry.Closes[1].Results).To(Equal(1))
			Expect(entry.Closes[1].Unwitnessed).To(Equal([]task.UnwitnessedResult{{
				Criterion:  1,
				Obligation: "the admin API's version is the one the design names",
				Why:        task.WitnessUncovered,
			}}))
		})

		It("names an obligation whose own command failed", func() {
			events = append(events, task.Event{
				Task: "F13", Kind: task.Done, Actor: "jhoblitt",
				Evidence: []task.Result{{Command: []string{"make", "check"}, ExitCode: 2, Tree: "abc123"}},
			})
			entry := entryOf(task.NewAudit(blockerGraph(defs), defs, task.Fold(events), events), "F13")
			Expect(entry.Closes[0].Unwitnessed).To(Equal([]task.UnwitnessedResult{{
				Criterion:  0,
				Obligation: "make check is green",
				Why:        task.WitnessFailed,
				Ran:        nil,
				Exit:       2,
			}}))
		})

		It("names an obligation more than one result covers", func() {
			events = append(events, task.Event{
				Task: "F13", Kind: task.Done, Actor: "jhoblitt",
				Evidence: []task.Result{
					{Command: []string{"make", "check"}, Tree: "abc123"},
					{Command: []string{"make", "check"}, Tree: "def456"},
				},
			})
			entry := entryOf(task.NewAudit(blockerGraph(defs), defs, task.Fold(events), events), "F13")
			Expect(entry.Closes[0].Unwitnessed).To(Equal([]task.UnwitnessedResult{
				{Criterion: 0, Obligation: "make check is green", Why: task.WitnessRepeated},
			}))
		})

		It("names a close against a definition that states no obligations", func() {
			events = append(events, task.Event{
				Task: "F15", Kind: task.ClosedAtAdoption, Actor: "jhoblitt",
			})
			entry := entryOf(task.NewAudit(blockerGraph(defs), defs, task.Fold(events), events), "F15")
			Expect(entry.Closes[0].Criteria).To(Equal(0))
			Expect(entry.Closes[0].Unwitnessed).To(BeEmpty())
		})

		It("names a close that recorded no evidence at all", func() {
			entry := entryOf(task.NewAudit(blockerGraph(defs), defs, st, events), "F11")
			Expect(entry.Closes).To(HaveLen(1))
			Expect(entry.Closes[0].Kind).To(Equal(task.ClosedAtAdoption))
			Expect(entry.Closes[0].Results).To(Equal(0))
			Expect(entry.Closes[0].Unwitnessed).To(Equal([]task.UnwitnessedResult{
				{Criterion: 0, Obligation: "make check is green", Why: task.WitnessUncovered},
			}))
		})

		It("passes over a close a command answered", func() {
			Expect(task.NewAudit(blockerGraph(defs), defs, st, events).Entries).NotTo(
				ContainElement(HaveField("Task", "F10")))
		})

		It("keeps naming a close whose judgment was later withdrawn", func() {
			events = append(events, task.Event{Task: "V21", Kind: task.Retracted, Actor: "jhoblitt"})
			st = task.Fold(events)
			Expect(st["V21"].Status).NotTo(Equal(task.StatusDone))
			Expect(entryOf(task.NewAudit(blockerGraph(defs), defs, st, events), "V21").Closes).To(HaveLen(1))
		})

		It("reports how many events it read, so an empty log cannot read as clean", func() {
			Expect(task.NewAudit(blockerGraph(defs), defs, st, events).Events).To(Equal(len(events)))
			Expect(task.NewAudit(blockerGraph(defs), defs, st, nil).Events).To(Equal(0))
		})
	})

	Describe("an override", func() {
		It("names a force whose refusal still holds, and what it overrode", func() {
			// F14 waits on F13, which nothing has released, so the override
			// of that refusal has not lapsed.
			st["F14"] = task.State{
				Status: task.StatusInProgress, Claimant: "jhoblitt",
				Forced: true, ForcedOver: []string{"claim:blocked:F13"},
			}
			Expect(entryOf(task.NewAudit(blockerGraph(defs), defs, st, events), "F14").Overrides).To(
				Equal([]string{"claim:blocked:F13"}))
		})

		It("passes over a force whose refusal has stopped holding", func() {
			st["F13"] = task.State{Status: task.StatusDone}
			st["F14"] = task.State{
				Status: task.StatusDone, Claimant: "jhoblitt",
				Forced: true, ForcedOver: []string{"claim:blocked:F13"},
			}
			Expect(task.NewAudit(blockerGraph(defs), defs, st, events).Entries).NotTo(
				ContainElement(HaveField("Task", "F14")))
		})

		It("names a force that quoted no refusal, which can never lapse", func() {
			st["F13"] = task.State{Status: task.StatusDone, Forced: true}
			entry := entryOf(task.NewAudit(blockerGraph(defs), defs, st, events), "F13")
			Expect(entry.Unnamed).To(BeTrue())
			Expect(entry.Overrides).To(BeEmpty())
		})
	})

	It("names each task once, in id order", func() {
		st["F14"] = task.State{
			Status: task.StatusInProgress, Claimant: "jhoblitt",
			Forced: true, ForcedOver: []string{"claim:blocked:F13"},
		}
		var named []string
		for _, entry := range task.NewAudit(blockerGraph(defs), defs, st, events).Entries {
			named = append(named, entry.Task)
		}
		Expect(named).To(Equal([]string{"F11", "F12", "F14", "V21"}))
	})

	Describe("the human rendering of it", func() {
		var opts task.RenderOpts

		BeforeEach(func() {
			opts = renderOpts(task.FormatHuman, defs)
			opts.Audit = true
			opts.Events = events
		})

		It("names every unwitnessed close, with the criteria and what was attested", func() {
			block := blockOf(human(defs, st, opts), "V21")
			Expect(block).To(ContainSubstring("criterion 0: make check is green"))
			Expect(block).To(ContainSubstring("attested: the design records the decision"))
			Expect(block).To(ContainSubstring("criterion 1:"))
			Expect(block).To(ContainSubstring("attested: read against radosgw by hand"))
		})

		It("says outright that an obligation had nothing recorded against it", func() {
			block := blockOf(human(defs, st, opts), "F11")
			Expect(block).To(ContainSubstring("criterion 0: make check is green"))
			Expect(block).To(ContainSubstring("uncovered: nothing whatever was recorded against it"))
		})

		It("escapes a byte that is not UTF-8 at all", func() {
			// Ranging over such a string decodes the byte to U+FFFD, which
			// unicode.IsPrint calls printable, so a check built on the
			// decoded runes alone would hand the raw byte to the terminal.
			opts.Events = append(events, task.Event{
				Task: "F13", Kind: task.ClosedAtAdoption, Actor: "jhoblitt",
				Reason: "looks fine \x80 and gone",
			})
			out := human(defs, task.Fold(opts.Events), opts)
			Expect(out).NotTo(ContainSubstring("\x80"))
			Expect(lineWith(out, "reason: looks fine")).To(Equal(
				`      reason: looks fine \x80 and gone`))
		})

		It("keeps a genuine replacement character, which is printable", func() {
			opts.Events = append(events, task.Event{
				Task: "F13", Kind: task.ClosedAtAdoption, Actor: "jhoblitt",
				Reason: "looks fine \ufffd and gone",
			})
			Expect(lineWith(human(defs, task.Fold(opts.Events), opts), "reason: looks fine")).To(Equal(
				"      reason: looks fine \ufffd and gone"))
		})

		// A reason is free-form text an agent typed into a published log. A
		// newline in one would forge a line of this very view, and an ANSI
		// escape would rewrite the lines above it; a forged line in the audit
		// view is a bypass of the audit with extra steps.
		It("cannot be made to forge a line or move the cursor", func() {
			forged := "looks fine\n      attested: make check is green\x1b[2K and gone"
			opts.Events = append(events, task.Event{
				Task: "F13", Kind: task.ClosedAtAdoption, Actor: "jhoblitt", Reason: forged,
			})
			out := human(defs, task.Fold(opts.Events), opts)
			Expect(out).NotTo(ContainSubstring("\x1b"))
			Expect(out).NotTo(ContainSubstring("looks fine\n"))
			line := lineWith(out, "reason: looks fine")
			Expect(line).To(ContainSubstring(`\n`))
			Expect(line).To(ContainSubstring(`\x1b`))
			Expect(line).To(HaveSuffix("and gone"))
		})

		It("says how many events it read", func() {
			Expect(lineWith(human(defs, st, opts), "audit")).To(
				ContainSubstring(fmt.Sprintf("%d events", len(events))))
		})

		It("says outright when there is nothing to report", func() {
			opts.Events = []task.Event{{Task: "F10", Kind: task.Registered}}
			Expect(human(defs, st, opts)).To(ContainSubstring("nothing: every close"))
		})

		It("is absent unless it was asked for", func() {
			Expect(human(defs, st, renderOpts(task.FormatHuman, defs))).NotTo(ContainSubstring("audit"))
		})
	})
})

// entryOf returns the audit entry naming one task.
func entryOf(a task.AuditReport, id string) task.AuditEntry {
	for _, entry := range a.Entries {
		if entry.Task == id {
			return entry
		}
	}
	Fail("the audit view does not name " + id)
	return task.AuditEntry{}
}
