package task_test

import (
	"bytes"
	"encoding/json"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// chronicled is the history of one task, or of the board where id is empty,
// rendered for a person.
func chronicled(events []task.Event, id string) string {
	GinkgoHelper()
	var out bytes.Buffer
	Expect(task.RenderHistory(&out, events, id)).To(Succeed())
	return out.String()
}

// documented is the same history as the document a caller parses.
func documented(events []task.Event, id string) string {
	GinkgoHelper()
	var out bytes.Buffer
	Expect(task.WriteHistory(&out, events, id)).To(Succeed())
	return out.String()
}

// worked is a task's whole life: added, started, answered once with a failing
// result, answered again with a passing one, and accepted.
func worked() []task.Event {
	return []task.Event{
		withCriteria("T-9", "gc-column"),
		{Task: "T-9", Kind: task.Started, Actor: "an implementer"},
		{Task: "T-9", Kind: task.Recorded, Actor: "an implementer", Results: []task.Result{
			{Criterion: "gc-column", Tree: "9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc", Data: map[string]any{"exit": json.Number("1")}},
		}},
		{Task: "T-9", Kind: task.Recorded, Actor: "an implementer", Results: []task.Result{
			{Criterion: "gc-column", Tree: "0000000000000000000000000000000000000000", Data: map[string]any{"exit": json.Number("0")}},
		}},
		{Task: "T-9", Kind: task.Closed, Actor: "the controller"},
	}
}

var _ = Describe("the history", func() {
	It("reports every event, in log order, where the fold reports the latest", func() {
		events := worked()
		b := task.Fold(events)
		answer, _ := b.Answer("T-9", "gc-column")
		Expect(answer.Data).To(HaveKeyWithValue("exit", json.Number("0")), "the fold keeps Wednesday")

		c := task.NewChronicle(events, "T-9")
		Expect(c.Events).To(HaveLen(5))
		Expect(c.Events[2].Results[0].Data).To(HaveKeyWithValue("exit", json.Number("1")),
			"and Monday is in the history, which is the whole of why it exists")
		Expect(c.Events[3].Results[0].Data).To(HaveKeyWithValue("exit", json.Number("0")))
	})

	It("carries the actor and the reason of every act", func() {
		events := []task.Event{
			withCriteria("T-9", "c"),
			{Task: "T-9", Kind: task.Started, Actor: "an implementer"},
			{Task: "T-9", Kind: task.Stopped, Actor: "an implementer", Reason: "the agent died mid-task"},
			{Task: "T-9", Kind: task.Forced, Actor: "the owner", Overrides: "incomplete", Reason: "a one-liner"},
		}
		text := chronicled(events, "T-9")
		Expect(text).To(ContainSubstring("stopped"))
		Expect(text).To(ContainSubstring("the agent died mid-task"))
		Expect(text).To(ContainSubstring("incomplete"))
		Expect(text).To(ContainSubstring("the owner"))
	})

	// What `show` leaves out on purpose, this prints: the data is the evidence,
	// and the verb that exists to show the evidence is the one that shows it
	// (yaml.go, Obligation.Tree).
	It("reports a removal and a restore as any act, each with its actor and its reason", func() {
		events := []task.Event{added("T-9", "t"), removed("T-9", "nobody will do it"), restored("T-9")}
		out := chronicled(events, "T-9")
		Expect(out).To(MatchRegexp(`(?m)^  removed +the controller  "nobody will do it"$`))
		Expect(out).To(MatchRegexp(`(?m)^  restored +the controller  "wanted after all"$`))
		Expect(documented(events, "T-9")).To(ContainSubstring("kind: removed\n"))
		Expect(documented(events, "T-9")).To(ContainSubstring("kind: restored\n"))
	})

	It("prints a result's data, which show does not", func() {
		events := []task.Event{
			withCriteria("T-9", "gc-column"),
			{Task: "T-9", Kind: task.Started, Actor: "an implementer"},
			{Task: "T-9", Kind: task.Recorded, Actor: "an implementer", Results: []task.Result{
				{Criterion: "gc-column", Data: map[string]any{"tail": "ok  example.com/app  4.1s"}},
			}},
		}
		Expect(chronicled(events, "T-9")).To(ContainSubstring("ok  example.com/app  4.1s"))
		Expect(documented(events, "T-9")).To(ContainSubstring("ok  example.com/app  4.1s"))

		var shown bytes.Buffer
		Expect(task.Describe(&shown, task.Fold(events), "T-9")).To(Succeed())
		Expect(shown.String()).NotTo(ContainSubstring("ok  example.com/app  4.1s"))
	})

	It("writes a number as the digits it was written with, not as a string", func() {
		events := []task.Event{
			withCriteria("T-9", "gc-column"),
			{Task: "T-9", Kind: task.Started, Actor: "an implementer"},
			{Task: "T-9", Kind: task.Recorded, Actor: "an implementer", Results: []task.Result{
				{Criterion: "gc-column", Data: map[string]any{
					"exit": json.Number("0"),
					"huge": json.Number("1000000000000000000000"),
				}},
			}},
		}
		for _, rendering := range []string{chronicled(events, "T-9"), documented(events, "T-9")} {
			Expect(rendering).To(ContainSubstring("exit: 0"))
			Expect(rendering).NotTo(ContainSubstring(`exit: "0"`))
			Expect(rendering).To(ContainSubstring("huge: 1000000000000000000000"),
				"the log keeps the text a number was written with, and so does this")
		}
	})

	It("answers about the board when no task is named, naming the task on every line", func() {
		events := []task.Event{
			withCriteria("T-9", "c"), withCriteria("V33", "c"),
			{Task: "V33", Kind: task.Started, Actor: "an implementer"},
		}
		board := strings.Split(strings.TrimRight(chronicled(events, ""), "\n"), "\n")
		Expect(board[0]).To(Equal("the board  3 events"))
		Expect(board).To(HaveLen(4), "the header and one line per event")
		Expect(board[3]).To(ContainSubstring("started"))
		Expect(board[3]).To(ContainSubstring("V33"), "a board-wide line says which task it is about")

		one := chronicled(events, "V33")
		Expect(one).To(HavePrefix("V33  2 events"))
		Expect(one).NotTo(ContainSubstring("T-9"))
	})

	It("answers about the spelling the board answers about", func() {
		events := []task.Event{withCriteria("T-9", "c")}
		Expect(task.NewChronicle(events, "t-9").Events).To(HaveLen(1),
			"an id is compared case-insensitively everywhere else")
	})

	It("reports a task the log holds nothing about as nothing, not as an error", func() {
		c := task.NewChronicle(worked(), "nosuch")
		Expect(c.Task).To(Equal("nosuch"))
		Expect(c.Events).To(BeEmpty())
		Expect(chronicled(worked(), "nosuch")).To(HavePrefix("nosuch  0 events"))
	})

	It("ties each entry to the commit that appended it", func() {
		events := worked()
		c := task.NewChronicle(events, "T-9")
		for i := range events {
			Expect(c.Events[i].Event).To(Equal(events[i].ID()))
		}
	})

	// THE RULE (status.go): the log is a branch people push to, so a rendering
	// for a terminal neutralizes what it prints. The data goes through the YAML
	// encoder instead, which quotes rather than cuts -- the one verb that shows
	// the evidence must not cut the evidence at 96 characters.
	It("neutralizes a title and quotes a tail a terminal would act on", func() {
		events := []task.Event{
			task.AddEvent(task.Def{
				ID: "T-9", Title: "a title\x1b[2K forging a line",
				Criteria: []task.Criterion{{Name: "c", Text: "t"}},
			}, "specs", ""),
			{Task: "T-9", Kind: task.Started, Actor: "an implementer"},
			{Task: "T-9", Kind: task.Recorded, Actor: "an implementer", Results: []task.Result{
				{Criterion: "c", Data: map[string]any{"tail": "a tail\x1b[2K forging a line " + strings.Repeat("x", 200)}},
			}},
		}
		text := chronicled(events, "T-9")
		Expect(text).NotTo(ContainSubstring("\x1b"))
		Expect(text).To(ContainSubstring(strings.Repeat("x", 200)), "the evidence is not cut")
	})
})
