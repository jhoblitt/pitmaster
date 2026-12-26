package task_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// prioritized sets a task's priority.
func prioritized(id string, priority int64) task.Event {
	return task.PriorityEvent(id, priority, "specs", "")
}

var _ = Describe("a priority", func() {
	It("round-trips at the version that has a rule for it", func() {
		for _, priority := range []int64{10, -3, 0} {
			e := prioritized("T-1", priority)
			line, err := e.Encode()
			Expect(err).NotTo(HaveOccurred())
			Expect(string(line)).To(ContainSubstring(`"v":5`), "an older binary has to be told to stop")
			back, err := task.Decode(line)
			Expect(err).NotTo(HaveOccurred())
			Expect(back).To(Equal(e))
			Expect(back.ID()).To(Equal(e.ID()))
		}
	})

	It("is part of what identifies the event", func() {
		ids := map[string]bool{}
		for _, priority := range []int64{0, 1, -1, 10} {
			ids[prioritized("T-1", priority).ID()] = true
		}
		Expect(ids).To(HaveLen(4))
	})

	It("is 0 until one is set, and then the last that was", func() {
		of := func(more ...task.Event) int64 {
			def, _ := task.Fold(append([]task.Event{withCriteria("T-1", "c")}, more...)).Def("T-1")
			return def.Priority
		}
		Expect(of()).To(BeZero())
		Expect(of(prioritized("t-1", 7))).To(Equal(int64(7)))
		Expect(of(prioritized("T-1", 7), prioritized("T-1", -2))).To(Equal(int64(-2)))
		Expect(of(prioritized("T-1", 7), prioritized("T-1", 0))).To(BeZero())
	})

	It("is refused on a task the board does not hold", func() {
		err := task.Fold([]task.Event{withCriteria("T-1", "c")}).Validate([]task.Event{prioritized("T-2", 1)})
		Expect(err).To(MatchError(task.ErrRejected))
	})

	It("is an event of its own behind the task that states one", func() {
		events := task.AddEvents([]task.Def{
			{ID: "T-1", Title: "t", Priority: 5}, {ID: "T-2", Title: "t"}, {ID: "T-3", Title: "t", Priority: -5, Conflicts: []string{"T-1"}},
		}, "specs", "the plan")
		kinds := make([]task.EventKind, 0, len(events))
		for _, e := range events {
			kinds = append(kinds, e.Kind)
			Expect(e.Reason).To(Equal("the plan"))
		}
		Expect(kinds).To(Equal([]task.EventKind{
			task.Added, task.Prioritized, task.Added, task.Conflicted, task.Added, task.Prioritized,
		}))
		Expect(task.Fold(nil).Validate(events)).To(Succeed())
	})

	It("is no gate's business", func() {
		b := task.Fold([]task.Event{withCriteria("T-1", "c"), withCriteria("T-2", "c"), prioritized("T-1", -100), prioritized("T-2", 100)})
		Expect(task.StartRefusals(b, "T-1")).To(BeEmpty())
	})

	DescribeTable("is read from what somebody wrote in decimal",
		func(text string, want int64, taken bool) {
			got, err := task.ParsePriority(text)
			if !taken {
				Expect(err).To(MatchError(ContainSubstring("is not a whole number")))
				return
			}
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal(want))
		},
		Entry("a number", "10", int64(10), true),
		Entry("a negative one", "-10", int64(-10), true),
		Entry("one with a leading zero, which is not octal", "010", int64(10), true),
		Entry("the largest that fits", "9223372036854775807", int64(9223372036854775807), true),
		Entry("one more than that", "9223372036854775808", int64(0), false),
		Entry("a fraction", "1.5", int64(0), false),
		Entry("a word", "high", int64(0), false),
		Entry("nothing", "", int64(0), false),
	)
})
