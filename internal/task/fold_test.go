package task_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// added is the event that brings a task into existence with a whole
// definition, which is what `add` writes.
func added(id, title string) task.Event {
	return task.AddEvent(task.Def{ID: id, Title: title}, "specs", "")
}

// withCriteria is a task added with one criterion, which is the least a task
// needs before the start gate will let it go.
func withCriteria(id string, names ...string) task.Event {
	criteria := make([]task.Criterion, 0, len(names))
	for _, name := range names {
		criteria = append(criteria, task.Criterion{Name: name, Text: "what " + name + " asks for"})
	}
	return task.AddEvent(task.Def{ID: id, Title: id, Criteria: criteria}, "specs", "")
}

// act is one event about a task that carries nothing but its kind.
func act(id string, kind task.EventKind) task.Event {
	return task.Event{Task: id, Kind: kind, Actor: "specs"}
}

var _ = Describe("the fold", func() {
	Describe("a task's definition", func() {
		It("is folded from the log, and nothing else holds it", func() {
			b := task.Fold([]task.Event{
				task.AddEvent(task.Def{
					ID:    "T-9",
					Title: "the schedule harness's parts-retired check",
					Tags:  map[string]string{"unit": "T", "area": "tooling"},
					Criteria: []task.Criterion{
						{Name: "gc-column", Text: "the GC column sums the shards", Command: "go test ./x"},
					},
				}, "the controller", "planned"),
			})

			def, declared := b.Def("T-9")
			Expect(declared).To(BeTrue())
			Expect(def.Title).To(Equal("the schedule harness's parts-retired check"))
			Expect(def.Tags).To(Equal(map[string]string{"unit": "T", "area": "tooling"}))
			Expect(def.Criteria).To(HaveLen(1))
			Expect(def.Criteria[0].Name).To(Equal("gc-column"))
			Expect(b.Status("T-9")).To(Equal(task.StatusReady), "criteria exist and nothing holds it")
		})

		It("takes each later change as its own act", func() {
			b := task.Fold([]task.Event{
				added("V33", "the prerequisite"),
				added("T-9", "the dependent"),
				task.DependEvent("T-9", []string{"V33"}, "the controller", "the harness waits on it"),
				task.TagEvent("T-9", map[string]string{"unit": "T"}, "specs", ""),
				task.CriteriaEvent("T-9", []task.Criterion{{Name: "gc-column", Text: "sums the shards"}}, "specs", ""),
			})

			def, _ := b.Def("T-9")
			Expect(def.Dependencies).To(Equal([]string{"V33"}))
			Expect(def.Tags).To(Equal(map[string]string{"unit": "T"}))
			Expect(def.Criteria).To(HaveLen(1))
			Expect(b.Status("T-9")).To(Equal(task.StatusBlocked), "V33 is not done")
		})

		It("applies a removal and leaves the event that added it in the log", func() {
			events := []task.Event{
				added("V33", "the prerequisite"),
				added("T-9", "the dependent"),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
				task.UndependEvent("T-9", []string{"V33"}, "specs", "it turned out not to wait on it"),
			}
			b := task.Fold(events)

			def, _ := b.Def("T-9")
			Expect(def.Dependencies).To(BeEmpty(), "the fold applies the removal")
			Expect(events[2].Kind).To(Equal(task.Depended),
				"the earlier answer stays in the log, which is what a removal is not allowed to erase")
			Expect(events[2].Dependencies).To(Equal([]string{"V33"}))

			// And the fold of the log up to the removal still says it waited.
			before, _ := task.Fold(events[:3]).Def("T-9")
			Expect(before.Dependencies).To(Equal([]string{"V33"}))
		})

		It("folds a removal of something never added to nothing at all", func() {
			b := task.Fold([]task.Event{
				added("T-9", "the dependent"),
				task.UndependEvent("T-9", []string{"V99"}, "specs", "a mistyped id nobody refused"),
				task.UntagEvent("T-9", []string{"unit"}, "specs", ""),
			})
			def, declared := b.Def("T-9")
			Expect(declared).To(BeTrue())
			Expect(def.Dependencies).To(BeEmpty())
			Expect(def.Tags).To(BeEmpty())
		})

		It("replaces the whole criteria list, in the order it was written", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "first", "second"),
				task.CriteriaEvent("T-9", []task.Criterion{
					{Name: "second", Text: "what second asks for"},
					{Name: "third", Text: "what third asks for"},
				}, "specs", "the first obligation was dropped"),
			})
			def, _ := b.Def("T-9")
			Expect(names(def.Criteria)).To(Equal([]string{"second", "third"}))
		})

		It("keeps a task the log holds events for and no definition added", func() {
			b := task.Fold([]task.Event{act("GHOST", task.Started)})
			Expect(b.Has("GHOST")).To(BeTrue(), "nothing is dropped")
			Expect(b.Declares("GHOST")).To(BeFalse())
			Expect(b.Status("GHOST")).To(BeEmpty(), "no status is invented for a task nothing added")
			Expect(b.IDs()).To(Equal([]string{"GHOST"}))
		})
	})

	Describe("ids", func() {
		It("folds two spellings of one id into one task, echoing the defined one", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "gc-column"),
				act("t-9", task.Started),
			})
			Expect(b.IDs()).To(Equal([]string{"T-9"}), "the spelling the definition gave is what is echoed back")
			Expect(b.Status("t-9")).To(Equal(task.StatusInProgress))
			Expect(b.State("T-9").Claimant).To(Equal("specs"))
		})
	})

	Describe("the status", func() {
		It("reaches done through a start and a close, and no stored field", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "gc-column"),
				act("T-9", task.Started),
				{Task: "T-9", Kind: task.Closed, Actor: "specs", CriteriaPin: "abc", Results: []task.Result{
					{Criterion: "gc-column", Data: map[string]any{"exit": 0}},
				}},
			})
			Expect(b.Status("T-9")).To(Equal(task.StatusDone))
			Expect(b.State("T-9").CriteriaPin).To(Equal("abc"))
			answer, answered := b.Answer("T-9", "gc-column")
			Expect(answered).To(BeTrue())
			Expect(answer.Criterion).To(Equal("gc-column"))
		})

		It("reports merged and unaccepted work as shipped, which is the point of the tool", func() {
			b := task.Fold([]task.Event{withCriteria("T-9", "c"), act("T-9", task.Shipped)})
			Expect(b.Status("T-9")).To(Equal(task.StatusShipped))
		})

		It("gives up a claim without moving work that had already merged", func() {
			merged := task.Fold([]task.Event{
				withCriteria("T-9", "c"), act("T-9", task.Started), act("T-9", task.Shipped),
				{Task: "T-9", Kind: task.Stopped, Actor: "specs", Reason: "the agent died"},
			})
			Expect(merged.Status("T-9")).To(Equal(task.StatusShipped),
				"a stop on merged work leaves it merged and unaccepted")
			Expect(merged.State("T-9").Claimant).To(BeEmpty())

			live := task.Fold([]task.Event{
				withCriteria("T-9", "c"), act("T-9", task.Started),
				{Task: "T-9", Kind: task.Stopped, Actor: "specs", Reason: "the agent died"},
			})
			Expect(live.Status("T-9")).To(Equal(task.StatusReady), "and on live work it is startable again")
			Expect(live.State("T-9").Claimant).To(BeEmpty())
		})

		It("withdraws an acceptance back to the claim it was reached from", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "c"), act("T-9", task.Started), act("T-9", task.Closed),
				act("T-9", task.Retracted),
			})
			Expect(b.Status("T-9")).To(Equal(task.StatusInProgress))
			Expect(b.State("T-9").CriteriaPin).To(BeEmpty(), "the pin goes with the judgment")
		})

		It("keeps an override on the record for ever, and names every refusal it quoted", func() {
			b := task.Fold([]task.Event{
				added("T-9", "no criteria"),
				{Task: "T-9", Kind: task.Forced, Actor: "specs", Overrides: "start:incomplete", Reason: "the owner said so"},
				{Task: "T-9", Kind: task.Forced, Actor: "specs", Overrides: "start:incomplete", Reason: "again"},
				{Task: "T-9", Kind: task.Forced, Actor: "specs", Overrides: "close:uncovered:c", Reason: "and again"},
				act("T-9", task.Started),
			})
			st := b.State("T-9")
			Expect(st.Forced).To(BeTrue())
			Expect(st.ForcedOver).To(Equal([]string{"start:incomplete", "close:uncovered:c"}),
				"once each, in the log's order, and a second force cannot erase the first")
		})

		It("holds a task whose criteria are gone, rather than reporting it ready", func() {
			b := task.Fold([]task.Event{added("T-9", "nobody said what finishing it means")})
			Expect(b.Status("T-9")).To(Equal(task.StatusDraft))
		})
	})

	Describe("a combination no table answers", func() {
		It("panics rather than keeping the status it met", func() {
			Expect(func() {
				task.Fold([]task.Event{{Task: "T-9", Kind: "frobnicated", Actor: "specs"}})
			}).To(PanicWith(ContainSubstring("frobnicated")))
		})
	})

	Describe("the order", func() {
		It("is the log's, so the later event of a kind supersedes the earlier", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "c"),
				{Task: "T-9", Kind: task.Started, Actor: "first"},
				{Task: "T-9", Kind: task.Started, Actor: "second"},
				{Task: "T-9", Kind: task.Recorded, Actor: "specs", Results: []task.Result{
					{Criterion: "c", Data: map[string]any{"exit": 1}},
				}},
				{Task: "T-9", Kind: task.Recorded, Actor: "specs", Results: []task.Result{
					{Criterion: "c", Data: map[string]any{"exit": 0}},
				}},
			})
			Expect(b.State("T-9").Claimant).To(Equal("second"))
			answer, answered := b.Answer("T-9", "c")
			Expect(answered).To(BeTrue())
			Expect(jsonOf(answer.Data["exit"])).To(Equal("0"),
				"the later answer is the one the gate reads, and Monday's stays in the log")
		})
	})
})

// names is the name of every criterion, in order.
func names(criteria []task.Criterion) []string {
	out := make([]string, 0, len(criteria))
	for _, c := range criteria {
		out = append(out, c.Name)
	}
	return out
}
