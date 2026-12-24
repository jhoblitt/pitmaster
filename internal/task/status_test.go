package task_test

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// tagged is a task added with its tags and one criterion, so that it reaches
// the board as something other than a draft.
func tagged(id, title string, tags map[string]string) task.Event {
	return task.AddEvent(task.Def{
		ID: id, Title: title, Tags: tags,
		Criteria: []task.Criterion{{Name: "c", Text: "what finishing " + id + " means"}},
	}, "specs", "")
}

// rendered is the board written for a person.
//
// It fills in a freshness report where the spec has not named one, because
// Render refuses a board whose freshness nothing read and most of these specs
// are about the rows rather than about the headline.
func rendered(b task.Board, opts task.RenderOpts) string {
	GinkgoHelper()
	if opts.Freshness.Origin.State == "" {
		opts.Freshness = task.Freshness{Origin: task.Origin{State: task.OriginInStep}}
	}
	var out bytes.Buffer
	Expect(task.Render(&out, b, opts)).To(Succeed())
	return out.String()
}

// uncolored is a rendering with the colors taken out of it: every escape
// sequence that selects one, and nothing else.
func uncolored(out string) string {
	return regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(out, "")
}

var _ = Describe("the board's rendering", func() {
	var board task.Board

	BeforeEach(func() {
		board = task.Fold([]task.Event{
			tagged("S1", "the base", map[string]string{"unit": "S"}),
			act("S1", task.Started), act("S1", task.Closed),
			tagged("S2", "merged and unaccepted", map[string]string{"unit": "S"}),
			act("S2", task.Shipped),
			tagged("T-9", "under way", map[string]string{"unit": "T", "area": "tooling"}),
			act("T-9", task.Started),
			added("T-10", "nobody said what finishing it means"),
			act("GHOST", task.Started),
		})
	})

	Describe("the groups", func() {
		It("groups by a tag, and by unit when the caller names none", func() {
			view := task.NewView(board, task.RenderOpts{Output: task.OutputText})
			Expect(view.Group).To(Equal("unit"))

			byName := map[string][]string{}
			for _, group := range view.Groups {
				for _, row := range group.Tasks {
					byName[group.Name] = append(byName[group.Name], row.ID)
				}
			}
			Expect(byName).To(Equal(map[string][]string{
				"S": {"S1", "S2"},
				"T": {"T-9"},
				"":  {"GHOST", "T-10"},
			}), "a task that carries no unit tag is still on the board")
		})

		It("groups by any other tag the caller names", func() {
			view := task.NewView(board, task.RenderOpts{Output: task.OutputText, Group: "area"})
			Expect(view.Group).To(Equal("area"))
			for _, group := range view.Groups {
				if group.Name == "tooling" {
					Expect(group.Tasks).To(HaveLen(1))
					Expect(group.Tasks[0].ID).To(Equal("T-9"))
				}
			}
		})

		It("renders the groups it was given first, and loses none it was not", func() {
			view := task.NewView(board, task.RenderOpts{Output: task.OutputText, Groups: []string{"T", "W"}})
			var names []string
			for _, group := range view.Groups {
				names = append(names, group.Name)
			}
			Expect(names).To(Equal([]string{"T", "W", "", "S"}))
			for _, group := range view.Groups {
				if group.Name == "W" {
					Expect(group.Tasks).To(BeEmpty(), "a group nothing carries the tag for is a row saying 0/0")
				}
			}
		})
	})

	// A tag names which tasks are being asked about, where a grouping names
	// how the same tasks are laid out, so a selection applies to both
	// renderings and the counts are the counts of what was asked for.
	Describe("the tags a board is narrowed to", func() {
		rowIDs := func(rows []task.Row) []string {
			out := make([]string, 0, len(rows))
			for i := range rows {
				out = append(out, rows[i].ID)
			}
			return out
		}

		It("selects every task when nothing is named", func() {
			Expect(task.Selected(board, nil)).To(HaveLen(5))
		})

		It("keeps the tasks carrying every pair, ANDed", func() {
			Expect(task.Selected(board, []task.Tag{{Key: "unit", Value: "S"}})).
				To(Equal([]string{"S1", "S2"}))
			Expect(task.Selected(board, []task.Tag{
				{Key: "area", Value: "tooling"}, {Key: "unit", Value: "T"},
			})).To(Equal([]string{"T-9"}), "both pairs are required, not either")
			Expect(task.Selected(board, []task.Tag{
				{Key: "area", Value: "tooling"}, {Key: "unit", Value: "S"},
			})).To(BeEmpty(), "no task carries both")
		})

		It("compares a value as written, so a key alone is not a match", func() {
			Expect(task.Selected(board, []task.Tag{{Key: "unit", Value: ""}})).To(BeEmpty())
			Expect(task.Selected(board, []task.Tag{{Key: "unit", Value: "s"}})).
				To(BeEmpty(), "a tag's value is not an id, and nothing folds its case")
		})

		It("counts what was asked for, in both renderings", func() {
			tags := []task.Tag{{Key: "unit", Value: "S"}}
			view := task.NewView(board, task.RenderOpts{Output: task.OutputText, Tags: tags})
			Expect(view.Totals.Tasks).To(Equal(2))
			Expect(view.Totals.Done).To(Equal(1))
			Expect(view.Totals.Shipped).To(Equal(1))

			listing := task.NewListing(board, task.RenderOpts{Output: task.OutputYAML, Tags: tags})
			Expect(rowIDs(listing.Tasks)).To(Equal([]string{"S1", "S2"}))
			Expect(listing.Totals.Tasks).To(Equal(2))
		})

		It("narrows the rows and not the fold, so what holds a task is still named", func() {
			held := task.Fold([]task.Event{
				tagged("V33", "the prerequisite", map[string]string{"unit": "V"}),
				tagged("T-9", "waits on it", map[string]string{"unit": "T"}),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
			})
			listing := task.NewListing(held, task.RenderOpts{
				Output: task.OutputYAML, Tags: []task.Tag{{Key: "unit", Value: "T"}},
			})
			Expect(rowIDs(listing.Tasks)).To(Equal([]string{"T-9"}))
			Expect(listing.Tasks[0].BlockedOn).To(Equal([]string{"V33"}),
				"the board was narrowed to a question, which does not change the answer the log gives")
		})
	})

	Describe("the counts", func() {
		It("add up to the tasks, every status counted once", func() {
			view := task.NewView(board, task.RenderOpts{Output: task.OutputText})
			c := view.Totals
			Expect(c.Tasks).To(Equal(5))
			Expect(c.Done).To(Equal(1))
			Expect(c.Shipped).To(Equal(1))
			Expect(c.InProgress).To(Equal(1))
			Expect(c.Draft).To(Equal(1))
			Expect(c.Unadded).To(Equal(1))
			Expect(c.Draft+c.Blocked+c.Ready+c.InProgress+c.Shipped+c.Done+c.Unadded).
				To(Equal(c.Tasks), "a board that loses a task is the failure the design refuses")
		})
	})

	Describe("the tasks taken off the board", func() {
		var (
			with, without []task.Event
			fresh         task.Freshness
		)

		BeforeEach(func() {
			without = []task.Event{
				tagged("S1", "the base", map[string]string{"unit": "S"}),
				act("S1", task.Started), act("S1", task.Closed),
				tagged("T-9", "under way", map[string]string{"unit": "T"}),
				act("T-9", task.Started),
			}
			with = append(slices.Clone(without),
				tagged("T-10", "the retired-shard check", map[string]string{"unit": "T"}),
				tagged("V22", "the only task of its unit", map[string]string{"unit": "V", "area": "docs"}),
				task.Event{Task: "T-10", Kind: task.Forced, Actor: "specs", Overrides: "unclaimed", Reason: "r"},
				removed("T-10", "no shard was ever retired"), removed("V22", "V23 does it\x1b[2K"),
			)
			fresh = task.Freshness{Origin: task.Origin{State: task.OriginInStep}}
		})

		It("are in no total, no percentage, no bar and no group, and are counted on a line of their own", func() {
			Expect(rendered(task.Fold(with), task.RenderOpts{Output: task.OutputText, Freshness: fresh})).To(Equal(
				`1 of 2 accepted (50%)
██████████████████████████████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░
0 merged and unaccepted, 1 in progress, 0 ready, 0 blocked, 0 draft
origin   in step, as this copy last heard
sync     no shipment recorded
removed  2 tasks

  S  1/1  █
  T  0/1  ●

  █ accepted   ● in progress   1 cell = 1 task
`))
		})

		It("are listed under that line with why, where the rows are asked for", func() {
			out := rendered(task.Fold(with), task.RenderOpts{Output: task.OutputText, Detail: true, Freshness: fresh})
			Expect(out).To(ContainSubstring(`
removed  2 tasks
  T-10  the retired-shard check    no shard was ever retired
  V22   the only task of its unit  V23 does it\x1b[2K

  S  `))
			Expect(out).To(HaveSuffix(`
S
  █ S1   done         the base

T
  ● T-9  in_progress  under way  specs

`), "and in no group's rows")
		})

		// What the board says with none removed is what it said before anything
		// could be, down to the width of the labels.
		It("add nothing to a board that has none", func() {
			Expect(rendered(task.Fold(without), task.RenderOpts{Output: task.OutputText, Detail: true, Freshness: fresh})).To(Equal(
				`1 of 2 accepted (50%)
██████████████████████████████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░
0 merged and unaccepted, 1 in progress, 0 ready, 0 blocked, 0 draft
origin  in step, as this copy last heard
sync    no shipment recorded

  S  1/1  █
  T  0/1  ●

  █ accepted   ● in progress   1 cell = 1 task

S
  █ S1   done         the base

T
  ● T-9  in_progress  under way  specs

`))
		})

		It("are narrowed with the rest by the tags a caller names", func() {
			narrowed := task.NewView(task.Fold(with), task.RenderOpts{
				Output: task.OutputText, Tags: []task.Tag{{Key: "unit", Value: "V"}},
			})
			Expect(narrowed.Removed).To(Equal([]task.RemovedRow{
				{ID: "V22", Title: "the only task of its unit", Reason: "V23 does it\x1b[2K"},
			}))
			Expect(narrowed.Groups).To(BeEmpty())
			Expect(narrowed.Totals).To(Equal(task.Counts{Removed: 1}))

			Expect(rendered(task.Fold(with), task.RenderOpts{
				Output: task.OutputText, Tags: []task.Tag{{Key: "unit", Value: "S"}},
			})).NotTo(ContainSubstring("removed"))
		})

		It("are counted apart from every other total, the overrides included", func() {
			want := task.NewView(task.Fold(without), task.RenderOpts{Output: task.OutputText}).Totals
			Expect(want.Removed).To(BeZero())
			want.Removed = 2
			Expect(task.NewView(task.Fold(with), task.RenderOpts{Output: task.OutputText}).Totals).To(Equal(want))
		})
	})

	Describe("the human rendering", func() {
		// The rows are the part of the board that grows with it, a row with
		// every task, so the summary is what is written and the rows are asked
		// for.
		It("writes the summary alone unless the rows are asked for", func() {
			out := rendered(board, task.RenderOpts{Output: task.OutputText})
			Expect(out).To(HavePrefix("1 of 5 accepted (20%)\n"))
			Expect(out).To(MatchRegexp(`(?m)^  S +1/2  █▒$`), "a row for every group, a cell for every task")
			Expect(out).To(MatchRegexp(`(?m)^  T +0/1  ●$`))
			Expect(out).To(MatchRegexp(`(?m)^  \(untagged\)  0/2  ·!$`))
			Expect(out).To(ContainSubstring("█ accepted"), "the legend the cells are read by")

			Expect(out).NotTo(MatchRegexp(`(?m)^T$`), "a group's heading is the start of its rows")
			Expect(out).NotTo(ContainSubstring("under way"), "T-9's row carries its title")
			Expect(out).NotTo(ContainSubstring("in_progress"), "a status is a column of the rows")
		})

		It("writes a row for every task, under its group, when the rows are asked for", func() {
			out := rendered(board, task.RenderOpts{Output: task.OutputText, Detail: true})
			Expect(out).To(MatchRegexp(`(?m)^  S +1/2  █▒$`), "the summary is still above them")
			Expect(out).To(MatchRegexp(`(?m)^S\n  █ S1 +done +the base$`))
			Expect(out).To(MatchRegexp(`(?m)^T\n  ● T-9 +in_progress +under way`))
			for _, id := range board.IDs() {
				Expect(out).To(MatchRegexp(`(?m)^  [█▒●○×·!] `+id+` `), "the row for %s", id)
			}
		})

		It("ends the summary on its legend where nothing is merged and unaccepted", func() {
			quiet := task.Fold([]task.Event{tagged("V33", "the prerequisite", map[string]string{"unit": "V"})})
			out := rendered(quiet, task.RenderOpts{Output: task.OutputText})
			Expect(out).To(HaveSuffix("\n\n  ○ ready   1 cell = 1 task\n"), "nothing follows the legend, a blank line included")
		})

		// The headline is the one count a reader comes for, the bar is that
		// count as a picture, and the line under it is every task the count
		// leaves out, by what it is waiting on.
		It("heads the summary with what is accepted, the flood bar, and where the rest stands", func() {
			lines := strings.Split(rendered(board, task.RenderOpts{Output: task.OutputText}), "\n")
			Expect(lines[0]).To(Equal("1 of 5 accepted (20%)"))
			Expect(lines[1]).To(Equal(strings.Repeat("█", 12)+strings.Repeat("▒", 12)+strings.Repeat("░", 36)),
				"a fifth accepted, a fifth merged and unaccepted")
			Expect(lines[2]).To(Equal("1 merged and unaccepted, 1 in progress, 0 ready, 0 blocked, 1 draft, 1 with no definition"))
		})

		It("writes every count of work that is defined, a count of none included", func() {
			quiet := task.Fold([]task.Event{tagged("V33", "the prerequisite", map[string]string{"unit": "V"})})
			lines := strings.Split(rendered(quiet, task.RenderOpts{Output: task.OutputText}), "\n")
			Expect(lines[2]).To(Equal("0 merged and unaccepted, 0 in progress, 1 ready, 0 blocked, 0 draft"),
				"an absent count never has to be told from a count of none")
		})

		It("names in the legend the marks the board draws, and no others", func() {
			out := rendered(board, task.RenderOpts{Output: task.OutputText})
			Expect(out).To(ContainSubstring(
				"\n  █ accepted   ▒ shipped, not accepted   ● in progress   · draft   ! no definition   1 cell = 1 task\n"))
			Expect(out).NotTo(ContainSubstring("○ ready"), "nothing on this board is ready")
		})

		It("gives a group with no task a row that says so", func() {
			out := rendered(board, task.RenderOpts{Output: task.OutputText, Groups: []string{"W"}})
			Expect(out).To(MatchRegexp(`(?m)^  W +0/0  no tasks$`))
		})

		Describe("a group with more tasks than its row has cells", func() {
			// wide is a board of one accepted task, and a group of `ready` tasks
			// with one more that waits on something.
			wide := func(ready int) task.Board {
				events := []task.Event{
					tagged("S1", "the base", map[string]string{"unit": "S"}),
					act("S1", task.Started), act("S1", task.Closed),
					tagged("W-held", "waits on the base of another board", map[string]string{"unit": "W"}),
					tagged("X1", "never done", map[string]string{"unit": "X"}),
					task.DependEvent("W-held", []string{"X1"}, "specs", ""),
				}
				for i := range ready {
					events = append(events, tagged(fmt.Sprintf("W%03d", i), "a task", map[string]string{"unit": "W"}))
				}
				return task.Fold(events)
			}

			It("draws a cell for every task while every group fits", func() {
				out := rendered(wide(59), task.RenderOpts{Output: task.OutputText})
				Expect(out).To(MatchRegexp(`(?m)^  W  0/60  ` + strings.Repeat("○", 59) + `×$`))
				Expect(out).To(HaveSuffix("   1 cell = 1 task\n"))
			})

			It("draws every group at one coarser scale once one does not, and says which", func() {
				out := rendered(wide(60), task.RenderOpts{Output: task.OutputText})
				Expect(out).To(MatchRegexp(`(?m)^  W  0/61  `+strings.Repeat("○", 30)+`×$`),
					"sixty ready tasks at two to the cell, and the one that waits keeps a cell of its own")
				Expect(out).To(MatchRegexp(`(?m)^  S   1/1  █$`), "the same scale, and a task is never drawn as nothing")
				Expect(out).To(HaveSuffix("   1 cell = 2 tasks\n"))
			})

			It("keeps every row inside the width however large a group grows", func() {
				out := rendered(wide(1000), task.RenderOpts{Output: task.OutputText})
				Expect(out).To(MatchRegexp(`(?m)^  W  0/1001  ` + strings.Repeat("○", 59) + `×$`))
				Expect(out).To(HaveSuffix("   1 cell = 17 tasks\n"))
			})
		})

		// The summary keeps this block, tasks though it lists. It is what a
		// close is owed on, and written only with the rows it would sit above
		// them, which on a long board is the part that scrolls away.
		It("names merged and unaccepted work outright in the summary, which is the point of the board", func() {
			out := rendered(board, task.RenderOpts{Output: task.OutputText})
			Expect(out).To(ContainSubstring("merged and unaccepted (1)\n  S2  "))
			Expect(out).NotTo(ContainSubstring("merged, unaccepted"), "which is S2's note in the rows")
		})

		It("says in a shipped task's row that it is merged and unaccepted", func() {
			Expect(rendered(board, task.RenderOpts{Output: task.OutputText, Detail: true})).
				To(ContainSubstring("merged, unaccepted"))
		})

		It("lists every task in the YAML whether or not the rows were asked for", func() {
			without := rendered(board, task.RenderOpts{Output: task.OutputYAML})
			Expect(without).To(ContainSubstring("id: T-9"))
			Expect(rendered(board, task.RenderOpts{Output: task.OutputYAML, Detail: true})).To(Equal(without))
		})

		It("says what holds a blocked task", func() {
			blocked := task.Fold([]task.Event{
				tagged("V33", "the prerequisite", map[string]string{"unit": "V"}),
				tagged("T-9", "the dependent", map[string]string{"unit": "T"}),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
			})
			Expect(rendered(blocked, task.RenderOpts{Output: task.OutputText, Detail: true})).
				To(ContainSubstring("waits on V33"))
		})

		It("names the tasks no definition added", func() {
			Expect(rendered(board, task.RenderOpts{Output: task.OutputText, Detail: true})).
				To(ContainSubstring("no definition"))
		})

		It("refuses a rendering it does not have, rather than defaulting to one", func() {
			var out bytes.Buffer
			Expect(task.Render(&out, board, task.RenderOpts{})).To(MatchError(ContainSubstring("no rendering is called")))
			Expect(out.String()).To(BeEmpty())
		})
	})

	// A color repeats what a mark already says, so a colored board is the plain
	// board with the colors added and nothing else changed.
	Describe("the colors", func() {
		It("draws the same board with them as without", func() {
			for _, detail := range []bool{false, true} {
				plain := rendered(board, task.RenderOpts{Output: task.OutputText, Detail: detail})
				colored := rendered(board, task.RenderOpts{Output: task.OutputText, Detail: detail, Color: true})
				Expect(colored).NotTo(Equal(plain))
				Expect(uncolored(colored)).To(Equal(plain))
			}
		})

		It("gives each state's mark a color of its own, wherever the mark is drawn", func() {
			out := rendered(board, task.RenderOpts{Output: task.OutputText, Detail: true, Color: true})
			Expect(out).To(ContainSubstring("\n\x1b[32m"+strings.Repeat("█", 12)+"\x1b[0m"+
				"\x1b[35m"+strings.Repeat("▒", 12)+"\x1b[0m"+
				"\x1b[2m"+strings.Repeat("░", 36)+"\x1b[0m\n"), "the flood bar")
			Expect(out).To(ContainSubstring("  1/2  \x1b[32m█\x1b[0m\x1b[35m▒\x1b[0m\n"),
				"accepted is green, and shipped is magenta")
			Expect(out).To(ContainSubstring("  0/1  \x1b[33m●\x1b[0m\n"), "in progress is yellow")
			Expect(out).To(ContainSubstring("  0/2  \x1b[2m·\x1b[0m\x1b[31m!\x1b[0m\n"),
				"a draft is faint, and a task with no definition is red")
			Expect(out).To(ContainSubstring("\n  \x1b[32m█\x1b[0m accepted   \x1b[35m▒\x1b[0m shipped, not accepted   "),
				"the legend")
			Expect(out).To(ContainSubstring("\n  \x1b[33m●\x1b[0m T-9 "), "the mark a task's line is headed with")
		})

		It("draws what is ready in blue and what is blocked in red", func() {
			held := task.Fold([]task.Event{
				tagged("V33", "the prerequisite", map[string]string{"unit": "V"}),
				tagged("T-9", "the dependent", map[string]string{"unit": "T"}),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
			})
			out := rendered(held, task.RenderOpts{Output: task.OutputText, Color: true})
			Expect(out).To(ContainSubstring("  T  0/1  \x1b[31m×\x1b[0m\n"))
			Expect(out).To(ContainSubstring("  V  0/1  \x1b[94m○\x1b[0m\n"))
		})

		// The colors are the only escape sequences the board writes, and it
		// spells every one of them itself.
		It("writes no escape but its own, whatever a title holds", func() {
			hostile := task.Fold([]task.Event{
				tagged("T-9", "a title\x1b[2K\x1b[35m", map[string]string{"unit": "T"}),
			})
			out := rendered(hostile, task.RenderOpts{Output: task.OutputText, Detail: true, Color: true})
			Expect(out).To(ContainSubstring(`a title\x1b[2K\x1b[35m`), "the title, with what it held named")
			Expect(out).NotTo(ContainSubstring("\x1b[2K"))
			Expect(out).NotTo(ContainSubstring("\x1b[35m"), "nothing on this board is shipped")
			Expect(uncolored(out)).NotTo(ContainSubstring("\x1b"))
		})

		It("colors nothing in the YAML", func() {
			Expect(rendered(board, task.RenderOpts{Output: task.OutputYAML, Color: true})).
				To(Equal(rendered(board, task.RenderOpts{Output: task.OutputYAML})))
		})
	})

	// A board is a branch, and a copy of a branch can be behind another copy,
	// ahead of it or divergent from it, with nothing in the rows saying which.
	// The report is what makes that visible rather than assumed.
	Describe("how fresh the board is", func() {
		// freshBoard renders the board with one freshness report.
		freshBoard := func(f task.Freshness) string {
			GinkgoHelper()
			return rendered(board, task.RenderOpts{Output: task.OutputText, Freshness: f})
		}

		It("refuses a board whose freshness nothing read, rather than printing a line it made up", func() {
			var out bytes.Buffer
			err := task.Render(&out, board, task.RenderOpts{Output: task.OutputText})
			Expect(err).To(MatchError(ContainSubstring("reports how fresh it is")))
			Expect(out.String()).To(BeEmpty(), "a board that says nothing about its freshness reads as current")
		})

		// The set is frozen, and this branch is the whole of what stands
		// between a state nothing in this package minted and the panic the
		// rendering makes of one.
		It("refuses a state this copy cannot stand in, naming it", func() {
			for _, out := range []task.Output{task.OutputText, task.OutputYAML} {
				var w bytes.Buffer
				err := task.Render(&w, board, task.RenderOpts{
					Output:    out,
					Freshness: task.Freshness{Origin: task.Origin{State: task.OriginState("sideways")}},
				})
				Expect(err).To(MatchError(ContainSubstring(`"sideways" is not a state`)))
				Expect(w.String()).To(BeEmpty())
			}
		})

		It("prints the report on every board, drift or none", func() {
			out := freshBoard(task.Freshness{Origin: task.Origin{State: task.OriginInStep}})
			Expect(freshLine(out, "origin")).To(ContainSubstring("in step"))
			Expect(freshLine(out, "origin")).To(ContainSubstring("as this copy last heard"),
				"in step is a claim about the tracking ref, not about what origin holds now")
			Expect(freshLine(out, "sync")).To(Equal("sync    no shipment recorded"))
		})

		DescribeTable("says which way this copy stands against the origin it last heard",
			func(o task.Origin, want ...string) {
				line := freshLine(freshBoard(task.Freshness{Origin: o}), "origin")
				for _, text := range want {
					Expect(line).To(ContainSubstring(text))
				}
			},
			Entry("no remote at all",
				task.Origin{State: task.OriginAbsent}, "no origin is configured", "never left this copy"),
			Entry("a remote nothing has been heard from",
				task.Origin{State: task.OriginUnheard}, "nothing heard from origin", "push publishes"),
			Entry("events this copy has not published",
				task.Origin{State: task.OriginAhead, Unpublished: 2},
				"as this copy last heard", "2 events unpublished", "push publishes them"),
			Entry("events origin held that this copy has not taken",
				task.Origin{State: task.OriginBehind, Untaken: 1},
				"as this copy last heard", "1 event untaken", "pull takes them"),
			Entry("two writers",
				task.Origin{State: task.OriginDiverged, Unpublished: 2, Untaken: 3},
				"diverged", "2 unpublished and 3 untaken", "nothing merges two logs"),
		)

		// Events carry no clock and a sync that shipped nothing wrote nothing,
		// so the log holds a position and no age whatever. The rendering says
		// the position and never pretends to the age.
		It("reports where sync's last shipment sits, as a position in the log", func() {
			out := freshBoard(task.Freshness{
				Events: 23,
				Origin: task.Origin{State: task.OriginInStep},
				Sync:   task.Shipments{Count: 3, LastAt: 19, Last: "api-errors"},
			})
			// The sync line only: a title is free text, and a board carrying
			// one that says "page" is not this rendering claiming an age.
			Expect(freshLine(out, "sync")).To(Equal("sync    3 shipments, the last at event 19 of 23"))
			Expect(freshLine(out, "sync")).NotTo(ContainSubstring("age"),
				"nothing in the log dates a sync run")
		})

		It("lines the two labels up with each other", func() {
			out := freshBoard(task.Freshness{Origin: task.Origin{State: task.OriginInStep}})
			origin, sync := freshLine(out, "origin"), freshLine(out, "sync")
			Expect(strings.Index(origin, "in step")).To(Equal(strings.Index(sync, "no shipment")))
		})

		It("carries it to a caller as values rather than as prose", func() {
			f := task.Freshness{
				Events: 23,
				Origin: task.Origin{
					State: task.OriginAhead, Local: "aa", LastHeard: "bb", Unpublished: 2,
				},
				Sync: task.Shipments{Count: 3, LastAt: 19, Last: "api-errors"},
			}
			listing := task.NewListing(board, task.RenderOpts{Output: task.OutputYAML, Freshness: f})
			Expect(listing.Freshness).To(Equal(f))
		})

		It("reports the log's freshness whatever the board was narrowed to", func() {
			f := task.Freshness{Events: 23, Origin: task.Origin{State: task.OriginAhead, Unpublished: 2}}
			opts := task.RenderOpts{
				Output:    task.OutputYAML,
				Tags:      []task.Tag{{Key: "unit", Value: "S"}},
				Freshness: f,
			}
			listing := task.NewListing(board, opts)
			Expect(listing.Tasks).To(HaveLen(2), "the rows are narrowed")
			Expect(listing.Freshness).To(Equal(f), "narrowing a question does not change how fresh the answer is")
		})
	})

	Describe("what comes out of the log", func() {
		// The log is a branch, and a branch is a thing people push to: a title
		// is chosen by whoever wrote the event.
		const forged = "a title\x1b[2K\n9 of 9 accepted (100%)"

		It("neutralizes a value that would forge a line of the rendering", func() {
			hostile := task.Fold([]task.Event{tagged("T-9", forged, map[string]string{"unit": "T"})})
			out := rendered(hostile, task.RenderOpts{Output: task.OutputText, Detail: true})
			Expect(out).NotTo(ContainSubstring("\x1b"))
			Expect(out).To(ContainSubstring(`\x1b`))
			Expect(regexp.MustCompile(`(?m)^\d+ of \d+ accepted \(\d+%\)$`).FindAllString(out, -1)).
				To(Equal([]string{"0 of 1 accepted (0%)"}), "the title forged a headline of its own")
		})

		It("bounds a value, so a kilobyte of it cannot bury the line it is on", func() {
			long := strings.Repeat("x", 4096)
			hostile := task.Fold([]task.Event{tagged("T-9", long, map[string]string{"unit": "T"})})
			for line := range strings.SplitSeq(rendered(hostile, task.RenderOpts{Output: task.OutputText, Detail: true}), "\n") {
				Expect(len(line)).To(BeNumerically("<", 400), "one line carried the whole title")
			}
		})

		It("quotes and bounds a value printed on its own", func() {
			Expect(task.Shown("a title")).To(Equal(`"a title"`))
			Expect(task.Shown("\x1b[2K")).To(Equal(`"\x1b[2K"`))
			Expect(task.Shown(strings.Repeat("x", 4096))).To(ContainSubstring("(truncated)"))
			Expect(len(task.Shown(strings.Repeat("x", 4096)))).To(BeNumerically("<", 160))
		})

		It("bounds a value in running text without quoting it", func() {
			Expect(task.Safe("T-9")).To(Equal("T-9"))
			Expect(task.Safe("T-9\n")).To(Equal(`T-9\n`))
			Expect(task.Safe(strings.Repeat("é", 4096))).To(HaveSuffix("…"))
		})

		It("quotes a value the reader acts on without bounding it", func() {
			Expect(task.Whole("a title")).To(Equal(`"a title"`))
			Expect(task.Whole("\x1b[2K")).To(Equal(`"\x1b[2K"`),
				"an unbounded rendering is not an unneutralized one")

			long := strings.Repeat("x", 4096)
			Expect(task.Whole(long)).To(Equal(`"` + long + `"`))
			Expect(task.Whole(long)).NotTo(ContainSubstring("(truncated)"))
			Expect(task.Whole(long)).NotTo(ContainSubstring("…"))
		})
	})
})
