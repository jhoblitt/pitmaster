package task_test

import (
	"bytes"
	"encoding/json"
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
func rendered(b task.Board, opts task.RenderOpts) string {
	var out bytes.Buffer
	Expect(task.Render(&out, b, opts)).To(Succeed())
	return out.String()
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
			view := task.NewView(board, task.RenderOpts{Format: task.FormatHuman})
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
			view := task.NewView(board, task.RenderOpts{Format: task.FormatHuman, Group: "area"})
			Expect(view.Group).To(Equal("area"))
			for _, group := range view.Groups {
				if group.Name == "tooling" {
					Expect(group.Tasks).To(HaveLen(1))
					Expect(group.Tasks[0].ID).To(Equal("T-9"))
				}
			}
		})

		It("renders the groups it was given first, and loses none it was not", func() {
			view := task.NewView(board, task.RenderOpts{Format: task.FormatHuman, Groups: []string{"T", "W"}})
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

	Describe("the counts", func() {
		It("add up to the tasks, every status counted once", func() {
			view := task.NewView(board, task.RenderOpts{Format: task.FormatHuman})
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

	Describe("the human rendering", func() {
		It("names merged and unaccepted work outright, which is the point of the board", func() {
			out := rendered(board, task.RenderOpts{Format: task.FormatHuman})
			Expect(out).To(ContainSubstring("merged and unaccepted (1)"))
			Expect(out).To(ContainSubstring("S2"))
			Expect(out).To(ContainSubstring("merged, unaccepted"))
		})

		It("says what holds a blocked task", func() {
			blocked := task.Fold([]task.Event{
				tagged("V33", "the prerequisite", map[string]string{"unit": "V"}),
				tagged("T-9", "the dependent", map[string]string{"unit": "T"}),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
			})
			Expect(rendered(blocked, task.RenderOpts{Format: task.FormatHuman})).
				To(ContainSubstring("waits on V33"))
		})

		It("names the tasks no definition added", func() {
			Expect(rendered(board, task.RenderOpts{Format: task.FormatHuman})).
				To(ContainSubstring("no definition"))
		})

		It("refuses a rendering it does not have, rather than defaulting to one", func() {
			var out bytes.Buffer
			Expect(task.Render(&out, board, task.RenderOpts{})).To(MatchError(ContainSubstring("no rendering is called")))
		})
	})

	Describe("the JSON rendering", func() {
		It("round-trips into the value the renderer wrote", func() {
			var out bytes.Buffer
			Expect(task.Render(&out, board, task.RenderOpts{Format: task.FormatJSON})).To(Succeed())

			var back task.View
			Expect(json.Unmarshal(out.Bytes(), &back)).To(Succeed())
			Expect(back).To(Equal(task.NewView(board, task.RenderOpts{Format: task.FormatJSON})))
		})
	})

	Describe("what comes out of the log", func() {
		// The log is a branch, and a branch is a thing people push to: a title
		// is chosen by whoever wrote the event.
		const forged = "a title\x1b[2K\nboard  ░░  everything is fine"

		It("neutralizes a value that would forge a line of the rendering", func() {
			hostile := task.Fold([]task.Event{tagged("T-9", forged, map[string]string{"unit": "T"})})
			out := rendered(hostile, task.RenderOpts{Format: task.FormatHuman})
			Expect(out).NotTo(ContainSubstring("\x1b"))
			Expect(out).To(ContainSubstring(`\x1b`))
			headlines := 0
			for line := range strings.SplitSeq(out, "\n") {
				if strings.HasPrefix(line, "board  ") {
					headlines++
				}
			}
			Expect(headlines).To(Equal(1), "the title forged a headline of its own")
		})

		It("bounds a value, so a kilobyte of it cannot bury the line it is on", func() {
			long := strings.Repeat("x", 4096)
			hostile := task.Fold([]task.Event{tagged("T-9", long, map[string]string{"unit": "T"})})
			for line := range strings.SplitSeq(rendered(hostile, task.RenderOpts{Format: task.FormatHuman}), "\n") {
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
	})
})
