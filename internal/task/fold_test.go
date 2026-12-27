package task_test

import (
	"strings"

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

// removed is a task taken off the board, and restored the same task put back.
func removed(id, reason string) task.Event {
	return task.Event{Task: id, Kind: task.Removed, Actor: "the controller", Reason: reason}
}

func restored(id string) task.Event {
	return task.Event{Task: id, Kind: task.Restored, Actor: "the controller", Reason: "wanted after all"}
}

// withdrawn is a task's acceptance taken back.
func withdrawn(id, reason string) task.Event {
	return task.Event{Task: id, Kind: task.Retracted, Actor: "dana", Reason: reason}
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

		DescribeTable("puts merged work somebody took up and gave back where it was, which is unaccepted",
			func(since ...task.Event) {
				b := task.Fold(append([]task.Event{withCriteria("T-9", "c"), act("T-9", task.Started), act("T-9", task.Shipped)},
					append(since, act("T-9", task.Stopped))...))
				Expect(b.Status("T-9")).To(Equal(task.StatusShipped))
				Expect(b.State("T-9").Claimant).To(BeEmpty())
				Expect(rendered(b, task.RenderOpts{Output: task.OutputText})).To(ContainSubstring("merged and unaccepted (1)"))
			},
			Entry("to accept it", act("T-9", task.Started)),
			Entry("a second time", act("T-9", task.Started), act("T-9", task.Stopped), act("T-9", task.Started)),
			Entry("and accepted, the acceptance being withdrawn",
				act("T-9", task.Started), act("T-9", task.Closed), act("T-9", task.Retracted)),
		)

		It("withdraws an acceptance back to the claim it was reached from", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "c"), act("T-9", task.Started), act("T-9", task.Closed),
				act("T-9", task.Retracted),
			})
			Expect(b.Status("T-9")).To(Equal(task.StatusInProgress))
			Expect(b.State("T-9").CriteriaPin).To(BeEmpty(), "the pin goes with the judgment")
		})

		DescribeTable("keeps who withdrew an acceptance, and why, until the task is accepted again",
			func(want *task.Withdrawal, since ...task.Event) {
				events := append([]task.Event{withCriteria("T-9", "c"), act("T-9", task.Started)}, since...)
				Expect(task.Fold(events).State("T-9").Withdrawal).To(Equal(want))
			},
			Entry("accepted", nil, act("T-9", task.Closed)),
			Entry("withdrawn", &task.Withdrawal{Actor: "dana", Reason: "it leaks"},
				act("T-9", task.Closed), withdrawn("T-9", "it leaks")),
			Entry("withdrawn and given back", &task.Withdrawal{Actor: "dana", Reason: "it leaks"},
				act("T-9", task.Closed), withdrawn("T-9", "it leaks"), act("T-9", task.Stopped), act("T-9", task.Started)),
			Entry("withdrawn and accepted again", nil,
				act("T-9", task.Closed), withdrawn("T-9", "it leaks"), act("T-9", task.Closed)),
			Entry("withdrawn a second time", &task.Withdrawal{Actor: "dana", Reason: "it still does"},
				act("T-9", task.Closed), withdrawn("T-9", "it leaks"), act("T-9", task.Closed), withdrawn("T-9", "it still does")),
			// No verb writes the second of these.
			Entry("an event that met no acceptance", &task.Withdrawal{Actor: "dana", Reason: "it leaks"},
				act("T-9", task.Closed), withdrawn("T-9", "it leaks"), withdrawn("T-9", "nothing to withdraw")),
		)

		It("keeps an override on the record for ever, and names every refusal it quoted", func() {
			b := task.Fold([]task.Event{
				added("T-9", "no criteria"),
				{Task: "T-9", Kind: task.Forced, Actor: "specs", Overrides: "incomplete", Reason: "the owner said so"},
				{Task: "T-9", Kind: task.Forced, Actor: "specs", Overrides: "incomplete", Reason: "again"},
				{Task: "T-9", Kind: task.Forced, Actor: "specs", Overrides: "uncovered:c", Reason: "and again"},
				act("T-9", task.Started),
			})
			st := b.State("T-9")
			Expect(st.Forced).To(BeTrue())
			Expect(st.ForcedOver).To(Equal([]string{"incomplete", "uncovered:c"}),
				"once each, in the log's order, and a second force cannot erase the first")
		})

		It("holds a task whose criteria are gone, rather than reporting it ready", func() {
			b := task.Fold([]task.Event{added("T-9", "nobody said what finishing it means")})
			Expect(b.Status("T-9")).To(Equal(task.StatusDraft))
		})
	})

	Describe("a removal", func() {
		// The remove verb refuses the last three, and the fold is not the gate:
		// a log that holds such a removal says the task was removed. Whoever
		// held it holds it no longer and no judgment stands, because a restore
		// puts it back as a task nobody has begun.
		DescribeTable("takes a task off the board whatever it met, and a restore asks its definition",
			func(before, after task.Status, events ...task.Event) {
				held := task.Fold(events)
				Expect(held.Status("T-9")).To(Equal(before), "the status the removal is to meet")

				gone := task.Fold(append(events, removed("T-9", "nobody will do it")))
				Expect(gone.Status("T-9")).To(Equal(task.StatusRemoved))
				Expect(gone.State("T-9").Claimant).To(BeEmpty())
				Expect(gone.State("T-9").CriteriaPin).To(BeEmpty())
				Expect(gone.State("T-9").Removal).To(Equal(
					task.Removal{Actor: "the controller", Reason: "nobody will do it"}))

				back := task.Fold(append(events, removed("T-9", "nobody will do it"), restored("T-9")))
				Expect(back.Status("T-9")).To(Equal(after))
				Expect(back.State("T-9").Claimant).To(BeEmpty())
				Expect(back.State("T-9").CriteriaPin).To(BeEmpty())
				Expect(back.State("T-9").Removal).To(Equal(task.Removal{}))
			},
			Entry("a draft", task.StatusDraft, task.StatusDraft, added("T-9", "no criteria")),
			Entry("a blocked task", task.StatusBlocked, task.StatusBlocked,
				withCriteria("V33", "c"), withCriteria("T-9", "c"),
				task.DependEvent("T-9", []string{"V33"}, "specs", "")),
			Entry("a ready task", task.StatusReady, task.StatusReady, withCriteria("T-9", "c")),
			// The fold stores ready here and draft above, where Board.Status
			// is what calls the task ready.
			Entry("a task whose claim was given up", task.StatusReady, task.StatusReady,
				withCriteria("T-9", "c"), act("T-9", task.Started), act("T-9", task.Stopped)),
			Entry("a task somebody holds", task.StatusInProgress, task.StatusReady,
				withCriteria("T-9", "c"), act("T-9", task.Started)),
			Entry("merged work", task.StatusShipped, task.StatusReady,
				withCriteria("T-9", "c"), act("T-9", task.Started), act("T-9", task.Shipped)),
			Entry("accepted work", task.StatusDone, task.StatusReady,
				withCriteria("T-9", "c"), act("T-9", task.Started),
				task.Event{Task: "T-9", Kind: task.Closed, Actor: "specs", CriteriaPin: "abc"}),
		)

		It("invents no status for a task nothing added", func() {
			ghost := task.Fold([]task.Event{removed("T-9", "a mistyped id")})
			Expect(ghost.Status("T-9")).To(BeEmpty())
			Expect(task.Fold([]task.Event{removed("T-9", "a mistyped id"), restored("T-9")}).Status("T-9")).To(BeEmpty())
		})

		DescribeTable("is undone by a restore and by no other event",
			func(e task.Event) {
				b := task.Fold([]task.Event{withCriteria("T-9", "c"), removed("T-9", "nobody will do it"), e})
				Expect(b.Status("T-9")).To(Equal(task.StatusRemoved))
				Expect(b.State("T-9").Claimant).To(BeEmpty(), "a claim on a removed task")
				Expect(b.State("T-9").CriteriaPin).To(BeEmpty(), "a judgment of a removed task")
			},
			Entry("added", withCriteria("T-9", "c")),
			Entry("depended", task.DependEvent("T-9", []string{"V33"}, "specs", "")),
			Entry("undepended", task.UndependEvent("T-9", []string{"V33"}, "specs", "")),
			Entry("criteria_set", task.CriteriaEvent("T-9", []task.Criterion{{Name: "d", Text: "t"}}, "specs", "")),
			Entry("tagged", task.TagEvent("T-9", map[string]string{"unit": "T"}, "specs", "")),
			Entry("untagged", task.UntagEvent("T-9", []string{"unit"}, "specs", "")),
			Entry("started", act("T-9", task.Started)),
			Entry("stopped", act("T-9", task.Stopped)),
			Entry("recorded", act("T-9", task.Recorded)),
			Entry("closed", task.Event{Task: "T-9", Kind: task.Closed, Actor: "specs", CriteriaPin: "abc"}),
			Entry("shipped", act("T-9", task.Shipped)),
			Entry("retracted", act("T-9", task.Retracted)),
			Entry("forced", act("T-9", task.Forced)),
			Entry("removed again", act("T-9", task.Removed)),
		)

		DescribeTable("leaves a task nobody removed where it stands when one is restored",
			func(want task.Status, events ...task.Event) {
				b := task.Fold(append(events, restored("T-9")))
				Expect(b.Status("T-9")).To(Equal(want))
			},
			Entry("a draft", task.StatusDraft, added("T-9", "no criteria")),
			Entry("a blocked task", task.StatusBlocked,
				withCriteria("T-9", "c"), task.DependEvent("T-9", []string{"V33"}, "specs", "")),
			Entry("a ready task", task.StatusReady, withCriteria("T-9", "c")),
			Entry("a task somebody holds", task.StatusInProgress, withCriteria("T-9", "c"), act("T-9", task.Started)),
			Entry("merged work", task.StatusShipped, withCriteria("T-9", "c"), act("T-9", task.Shipped)),
			Entry("accepted work", task.StatusDone, withCriteria("T-9", "c"), act("T-9", task.Closed)),
		)

		It("keeps the definition and the results through both", func() {
			whole := []task.Event{
				withCriteria("V33", "c"),
				task.AddEvent(task.Def{
					ID: "T-9", Title: "the retired-shard check", Tags: map[string]string{"unit": "T"},
					Dependencies: []string{"V33"},
					Criteria:     []task.Criterion{{Name: "scripts", Text: "they run"}},
				}, "specs", ""),
				{Task: "T-9", Kind: task.Recorded, Actor: "specs", Results: []task.Result{
					{Criterion: "scripts", Data: map[string]any{"exit": 0}},
				}},
			}
			before, _ := task.Fold(whole).Def("T-9")
			for name, b := range map[string]task.Board{
				"removed":  task.Fold(append(whole, removed("T-9", "nobody will do it"))),
				"restored": task.Fold(append(whole, removed("T-9", "nobody will do it"), restored("T-9"))),
			} {
				def, declared := b.Def("T-9")
				Expect(declared).To(BeTrue(), name)
				Expect(def).To(Equal(before), name)
				answer, answered := b.Answer("T-9", "scripts")
				Expect(answered).To(BeTrue(), name)
				Expect(answer.Data).To(HaveKeyWithValue("exit", 0), name)
			}
		})
	})

	Describe("an answer", func() {
		result := func(exit int) task.Event {
			return task.Event{Task: "T-9", Kind: task.Recorded, Actor: "specs", Results: []task.Result{
				{Criterion: "c", Tree: strings.Repeat("a", 40), Data: map[string]any{"exit": exit}},
			}}
		}

		again := func(since ...task.Event) []task.Event {
			return append([]task.Event{result(0), act("T-9", task.Closed), withdrawn("T-9", "no")}, since...)
		}

		DescribeTable("covers its criterion unless an acceptance of the task was withdrawn and none has rested on it since",
			func(covered, outdated bool, since []task.Event) {
				b := task.Fold(append([]task.Event{withCriteria("T-9", "c"), act("T-9", task.Started)}, since...))
				answer, answered := b.Answer("T-9", "c")
				Expect(answered).To(Equal(covered), "covered")
				Expect(b.Outdated("T-9", "c")).To(Equal(outdated), "outdated")
				if !covered {
					Expect(answer).To(BeZero(), "what no longer covers it is history's to print")
					return
				}
				Expect(answer.Tree).NotTo(BeEmpty(), "the tree it named")
			},
			Entry("none recorded", false, false, nil),
			Entry("recorded", true, false, []task.Event{result(0)}),
			Entry("accepted on", true, false, []task.Event{result(0), act("T-9", task.Closed)}),
			Entry("withdrawn", false, true, again()),
			Entry("withdrawn, with none recorded", false, false,
				[]task.Event{act("T-9", task.Closed), withdrawn("T-9", "no")}),
			Entry("recorded again", true, false, again(result(1))),
			Entry("withdrawn twice", false, true,
				again(result(1), act("T-9", task.Closed), withdrawn("T-9", "no"))),
			Entry("withdrawn, and the task removed and restored", false, true,
				again(act("T-9", task.Stopped), removed("T-9", "r"), restored("T-9"))),
			Entry("withdrawn, and the list of criteria replaced", false, true,
				again(task.Event{Task: "T-9", Kind: task.CriteriaSet, Actor: "dana", Criteria: []task.Criterion{
					{Name: "c", Text: "reworded"},
				}})),
			// The verb refuses it, there being no acceptance to withdraw, and a log
			// that holds one anyway withdrew nothing.
			Entry("a retraction of a task nobody accepted", true, false, []task.Event{result(0), withdrawn("T-9", "no")}),

			Entry("accepted on once more", true, false, again(act("T-9", task.Closed))),
			Entry("accepted on once more, and withdrawn", false, true,
				again(act("T-9", task.Closed), withdrawn("T-9", "no"))),
			Entry("an acceptance forced past the criterion", false, true,
				again(forcedOver("T-9", "uncovered:c"), act("T-9", task.Closed))),
			Entry("an acceptance forced past another", true, false,
				again(forcedOver("T-9", "uncovered:other"), act("T-9", task.Closed))),
			Entry("an acceptance forced past the criterion before it was answered", true, false, []task.Event{
				forcedOver("T-9", "uncovered:c"), act("T-9", task.Closed), withdrawn("T-9", "no"),
				result(0), act("T-9", task.Closed), withdrawn("T-9", "no"), act("T-9", task.Closed),
			}),
		)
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
