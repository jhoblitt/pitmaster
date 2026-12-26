package task_test

import (
	"bytes"
	"cmp"
	"errors"
	"maps"
	"math/rand/v2"
	"regexp"
	"runtime"
	"slices"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// nextOf is what `next` lists for a log of these events.
func nextOf(events []task.Event, tags ...task.Tag) task.Next {
	return task.NewNext(task.Fold(events), task.NextOpts{Tags: tags})
}

// lines is the ids of rows, in their order.
func lines(rows []task.NextRow) []string {
	out := make([]string, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].ID)
	}
	return out
}

// startable is a task a start is let through for, with a unit and what it waits
// on.
func startable(id, unit string, on ...string) task.Event {
	return task.AddEvent(task.Def{
		ID: id, Title: "the work of " + id, Tags: map[string]string{"unit": unit}, Dependencies: on,
		Criteria: []task.Criterion{{Name: "c", Text: "what finishing it means"}},
	}, "specs", "")
}

// generated is the log of a board of up to eight tasks, with every kind of event
// that bears on what can be started.
func generated(r *rand.Rand) []task.Event {
	ids := []string{"T-1", "T-2", "T-3", "T-4", "T-5", "T-6", "T-7", "T-8"}
	r.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
	some := func() string { return ids[r.IntN(len(ids))] }
	var events []task.Event
	for _, id := range ids[:3+r.IntN(6)] {
		def := task.Def{ID: id, Title: id, Tags: map[string]string{"unit": string("ab"[r.IntN(2)])}}
		if r.IntN(6) > 0 {
			def.Criteria = []task.Criterion{{Name: "c", Text: "what finishing it means"}}
		}
		for range max(0, r.IntN(5)-2) {
			if on := some(); on != id {
				def.Dependencies = append(def.Dependencies, on)
			}
		}
		events = append(events, task.AddEvent(def, "specs", ""))
	}
	for range r.IntN(12) {
		events = append(events, conflicted(some(), some()))
	}
	for range r.IntN(9) {
		events = append(events, prioritized(some(), int64(r.IntN(7)-2)))
	}
	kinds := []task.EventKind{
		task.Started, task.Started, task.Closed, task.Closed, task.Stopped, task.Shipped, task.Retracted, task.Restored,
	}
	for range r.IntN(12) {
		switch r.IntN(8) {
		case 0:
			events = append(events, removed(some(), "not wanted"))
		case 1:
			// Half of them past something the task does wait for, or they would
			// waive a refusal nothing raises nearly every time.
			waived := forcedOver(some(), "conflict:"+some())
			for i := range events {
				if e := &events[i]; r.IntN(2) == 0 && e.Kind == task.Added && len(e.Dependencies) > 0 {
					waived.Task, waived.Overrides = e.Task, "blocked:"+e.Dependencies[0]
				}
			}
			events = append(events, waived)
		case 2:
			// Work in progress can come to wait for a task, too.
			if id, on := some(), some(); id != on {
				events = append(events, task.DependEvent(id, []string{on}, "specs", ""))
			}
		case 3:
			// Work begun with no criteria, which only a force lets through and which
			// no answer finishes.
			for i := range events {
				if e := events[i]; e.Kind == task.Added && len(e.Criteria) == 0 {
					events = append(events, forcedOver(e.Task, "incomplete"), act(e.Task, task.Started))
					break
				}
			}
		default:
			events = append(events, act(some(), kinds[r.IntN(len(kinds))]))
		}
	}
	// Two conflicts that share a task, with that end of one first in line or work
	// begun on it, which may wait for the other end or for a task apart, or with
	// the other end merged and waited for, with criteria or without: chance alone
	// leaves the shared task held by nothing else too seldom.
	if r.IntN(4) > 0 {
		events = append(events, conflicted(ids[0], ids[1]), conflicted(ids[1], ids[2]), prioritized(ids[1], int64(1+r.IntN(6))))
		switch r.IntN(4) {
		case 0:
			events = append(events, act(ids[0], task.Started))
		case 1:
			events = append(events, prioritized(ids[0], 7))
		case 2:
			events = append(events, act(ids[2], task.Shipped), task.DependEvent(ids[1], []string{ids[2]}, "specs", ""))
			if r.IntN(2) == 0 {
				events = append(events, task.CriteriaEvent(ids[2], nil, "specs", ""))
			}
		default:
			events = append(events, act(ids[0], task.Started), task.DependEvent(ids[0], []string{ids[2+r.IntN(2)]}, "specs", ""))
		}
	}
	return events
}

// forcedOver is an override of one refusal.
func forcedOver(id, refusal string) task.Event {
	return task.Event{Task: id, Kind: task.Forced, Actor: "dana", Overrides: refusal}
}

// addedAt is where in the log a task was added.
func addedAt(events []task.Event, id string) int {
	return slices.IndexFunc(events, func(e task.Event) bool { return e.Kind == task.Added && e.Task == id })
}

// mostUrgent is the highest priority among a task and whatever unfinished waits
// for it, asked the slow way round: from the task to its dependents, and from one
// of those that is in progress to the tasks it holds by a conflict.
func mostUrgent(b task.Board, id string) int64 {
	def, _ := b.Def(id)
	most := def.Priority
	seen := map[string]bool{id: true}
	for reach := []string{id}; len(reach) > 0; reach = reach[1:] {
		waiting, waiver := b.Dependents(reach[0]), "blocked:"+reach[0]
		if !b.Declares(reach[0]) {
			waiver = "undeclared:" + reach[0]
		}
		for _, on := range slices.Clone(waiting) {
			if st := b.State(on); st.Status != task.StatusInProgress || slices.Contains(st.ForcedOver, waiver) {
				continue
			}
			for _, with := range conflictsOf(b, on) {
				if b.Status(with) != task.StatusInProgress && !b.State(with).Merged {
					waiting = append(waiting, with)
				}
			}
		}
		for _, waiting := range waiting {
			if s := b.Status(waiting); seen[waiting] || s == task.StatusDone || s == task.StatusRemoved {
				continue
			}
			seen[waiting] = true
			def, _ := b.Def(waiting)
			most = max(most, def.Priority)
			reach = append(reach, waiting)
		}
	}
	return most
}

var _ = Describe("next", func() {
	Describe("the order", func() {
		It("is by priority, and by when the board got the task among equals", func() {
			Expect(lines(nextOf([]task.Event{
				startable("T-9", "a"), startable("T-5", "a"), startable("T-7", "a"), startable("T-1", "a"),
				prioritized("T-7", 3), prioritized("T-9", -1),
			}).Tasks)).To(Equal([]string{"T-7", "T-5", "T-1", "T-9"}))
		})

		It("goes by when a task was added, whatever named it before or states it again", func() {
			Expect(lines(nextOf([]task.Event{
				task.TagEvent("T-2", map[string]string{"unit": "a"}, "specs", ""),
				startable("T-1", "a"), startable("T-2", "a"), startable("T-1", "a"),
			}).Tasks)).To(Equal([]string{"T-1", "T-2"}))
		})

		It("counts a task as the most urgent of what waits for it, through others, and says whose that is", func() {
			rows := nextOf([]task.Event{
				startable("other", "a"), startable("base", "a"), startable("middle", "a", "base"), startable("urgent", "a", "middle"),
				prioritized("other", 50), prioritized("base", 1), prioritized("middle", -5), prioritized("urgent", 90),
			}).Tasks
			Expect(lines(rows)).To(Equal([]string{"base", "other"}))
			Expect(rows[0].Priority).To(Equal(int64(1)))
			Expect(rows[0].EffectivePriority).To(Equal(int64(90)))
			Expect(rows[0].InheritedFrom).To(Equal("urgent"))
			Expect(rows[1].InheritedFrom).To(BeEmpty())
		})

		It("says a task's priority is its own where nothing waiting for it is more urgent", func() {
			rows := nextOf([]task.Event{
				startable("urgent", "a", "base"), startable("base", "a"), prioritized("urgent", 5), prioritized("base", 5),
			}).Tasks
			Expect(lines(rows)).To(Equal([]string{"base"}))
			Expect(rows[0].InheritedFrom).To(BeEmpty())
		})

		DescribeTable("takes nothing from a task that is finished with",
			func(end ...task.Event) {
				rows := nextOf(append([]task.Event{
					startable("base", "a"), startable("urgent", "a", "base"), prioritized("urgent", 90),
				}, end...)).Tasks
				Expect(lines(rows)).To(Equal([]string{"base"}))
				Expect(rows[0].EffectivePriority).To(BeZero())
			},
			Entry("done", act("urgent", task.Closed)),
			Entry("removed", removed("urgent", "not wanted")),
		)

		// running holds urgent by a conflict, and waits for base in its turn. The
		// stream is whatever else somebody keeps adding.
		Describe("what the work that holds a task by a conflict waits for", func() {
			events := func(more ...task.Event) []task.Event {
				return append([]task.Event{
					startable("stream", "a"), startable("base", "a"), startable("running", "a"), startable("urgent", "a"),
					prioritized("stream", 50), prioritized("urgent", 100), conflicted("urgent", "running"),
					act("running", task.Started), task.DependEvent("running", []string{"base"}, "specs", ""),
				}, more...)
			}

			It("counts as that task does, and says whose number it is", func() {
				rows := nextOf(events()).Tasks
				Expect(lines(rows)).To(Equal([]string{"base", "stream"}))
				Expect(rows[0]).To(And(HaveField("Priority", int64(0)), HaveField("EffectivePriority", int64(100)),
					HaveField("InheritedFrom", "urgent")))
				Expect(rows[1].InheritedFrom).To(BeEmpty())
			})

			DescribeTable("does so at any distance",
				func(want string, more ...task.Event) {
					rows := nextOf(events(more...)).Tasks
					Expect(lines(rows)).To(HaveExactElements(want, "stream"))
					Expect(rows[0].EffectivePriority).To(Equal(int64(100)))
				},
				Entry("where that waits for another in its turn", "first",
					startable("first", "a"), task.DependEvent("base", []string{"first"}, "specs", "")),
				Entry("where that is held by a conflict as well", "first",
					startable("first", "a"), startable("beside", "a"), conflicted("beside", "base"),
					act("beside", task.Started), task.DependEvent("beside", []string{"first"}, "specs", "")),
				Entry("where the task it holds is itself waited for", "base",
					startable("wanted", "a", "urgent"), prioritized("urgent", 0), prioritized("wanted", 100)),
				// Each holds the other: base cannot start beside running, which
				// cannot end before it.
				Entry("where the work holds that one too, and both wait for another", "first",
					conflicted("base", "running"), startable("first", "a"),
					task.DependEvent("base", []string{"first"}, "specs", "")),
			)

			DescribeTable("counts for no more than its own",
				func(more ...task.Event) {
					rows := nextOf(events(more...)).Tasks
					Expect(rows[len(rows)-1]).To(And(HaveField("ID", "base"), HaveField("EffectivePriority", int64(0))))
				},
				Entry("where somebody let the work go ahead of it", forcedOver("running", "blocked:base")),
				Entry("where the task held is in progress too", act("urgent", task.Started)),
				Entry("where the work of the task held has merged", act("urgent", task.Shipped)),
				Entry("where that task is done", act("urgent", task.Closed)),
				Entry("where that task has been removed", removed("urgent", "not wanted")),
				Entry("where the two no longer conflict", unconflicted("urgent", "running")),
			)
		})
	})

	Describe("two tasks that conflict", func() {
		events := func(more ...task.Event) []task.Event {
			return append([]task.Event{
				startable("V-27", "a"), startable("V-28", "b"), startable("V-29", "b"), conflicted("V-27", "V-28"),
			}, more...)
		}

		It("are not both listed: the one that sorts first is, and the other is named with it", func() {
			got := nextOf(events())
			Expect(lines(got.Tasks)).To(Equal([]string{"V-27", "V-29"}))
			Expect(lines(got.LeftOut)).To(Equal([]string{"V-28"}))
			Expect(got.LeftOut[0].ConflictsWith).To(Equal([]string{"V-27"}))

			got = nextOf(events(prioritized("V-28", 1)))
			Expect(lines(got.Tasks)).To(Equal([]string{"V-28", "V-29"}))
			Expect(lines(got.LeftOut)).To(Equal([]string{"V-27"}))
		})

		It("leave a third its place, where the one it conflicts with is left out itself", func() {
			got := nextOf(events(conflicted("V-28", "V-29")))
			Expect(lines(got.Tasks)).To(Equal([]string{"V-27", "V-29"}))
		})

		It("are neither listed nor left out for it where one is in progress, a start being refused", func() {
			got := nextOf(events(act("V-27", task.Started)))
			Expect(lines(got.Tasks)).To(Equal([]string{"V-29"}))
			Expect(got.LeftOut).To(BeEmpty())
		})

		It("are judged over the whole board, whatever tag was asked for", func() {
			got := nextOf(events(), task.Tag{Key: "unit", Value: "b"})
			Expect(lines(got.Tasks)).To(Equal([]string{"V-29"}))
			Expect(lines(got.LeftOut)).To(Equal([]string{"V-28"}))
			Expect(got.LeftOut[0].ConflictsWith).To(Equal([]string{"V-27"}))
		})
	})

	// running is in progress and holds urgent, which conflicts with it. minor
	// conflicts with urgent alone, so the gate would let it start.
	Describe("a task held only by a conflict with work in progress", func() {
		events := func(more ...task.Event) []task.Event {
			return append([]task.Event{
				startable("minor", "a"), startable("running", "a"), startable("urgent", "b"), startable("apart", "a"),
				conflicted("urgent", "running"), conflicted("minor", "urgent"), act("running", task.Started),
			}, more...)
		}
		conflictsWith := func(n task.Next) map[string][]string {
			out := map[string][]string{}
			for _, row := range n.LeftOut {
				out[row.ID] = row.ConflictsWith
			}
			return out
		}

		It("keeps a less urgent one it conflicts with off the list, and is first on it when that work ends", func() {
			board := events(prioritized("urgent", 5))
			got := nextOf(board)
			Expect(lines(got.Tasks)).To(Equal([]string{"apart"}))
			Expect(conflictsWith(got)).To(Equal(map[string][]string{"minor": {"urgent"}}))
			Expect(task.StartRefusals(task.Fold(board), "minor")).To(BeEmpty(), "the list advises, and the gate does not ask")

			got = nextOf(append(board, act("running", task.Closed)))
			Expect(lines(got.Tasks)).To(Equal([]string{"urgent", "apart"}))
			Expect(conflictsWith(got)).To(Equal(map[string][]string{"minor": {"urgent"}}))
		})

		It("is what an empty list names, where nothing else can start", func() {
			got := nextOf(events(prioritized("urgent", 5), act("apart", task.Closed)))
			Expect(got.Tasks).To(BeEmpty())
			Expect(conflictsWith(got)).To(HaveKey("minor"))
			Expect(got.Held).To(HaveExactElements(HaveField("ID", "urgent"), HaveField("ID", "running")),
				"minor is not held: it could be started")
		})

		It("is judged over the whole board, whatever tag was asked for", func() {
			got := nextOf(events(prioritized("urgent", 5)), task.Tag{Key: "unit", Value: "a"})
			Expect(lines(got.Tasks)).To(Equal([]string{"apart"}))
			Expect(conflictsWith(got)).To(HaveKey("minor"))
		})

		DescribeTable("keeps nobody back where it is not the more urgent, or waits for something else as well",
			func(more ...task.Event) { Expect(lines(nextOf(events(more...)).Tasks)).To(ContainElement("minor")) },
			Entry("a tie, nobody having ranked either"),
			Entry("a tie of priorities somebody set", prioritized("urgent", 5), prioritized("minor", 5)),
			Entry("a lower one", prioritized("urgent", -1)),
			Entry("a dependency that is not done", prioritized("urgent", 5), task.DependEvent("urgent", []string{"apart"}, "specs", "")),
			Entry("no criteria", added("bare", "nobody wrote them"), prioritized("bare", 5),
				conflicted("bare", "running"), conflicted("bare", "minor")),
			Entry("work that has merged, which waits for nothing", prioritized("urgent", 5), act("urgent", task.Shipped)),
			// The running work cannot end before the task it would be kept from.
			Entry("work in progress that waits for that very task", prioritized("urgent", 5),
				task.DependEvent("running", []string{"minor"}, "specs", "")),
			Entry("work in progress that waits for it through another", prioritized("urgent", 5),
				startable("between", "a", "minor"), task.DependEvent("running", []string{"between"}, "specs", "")),
			Entry("work in progress that nobody has written criteria for", added("bare", "nobody wrote them"),
				prioritized("urgent", 5), conflicted("bare", "urgent"), forcedOver("bare", "incomplete"), act("bare", task.Started)),
			Entry("work in progress of which one waits and one does not", prioritized("urgent", 5),
				startable("beside", "a"), conflicted("beside", "urgent"), act("beside", task.Started),
				task.DependEvent("running", []string{"minor"}, "specs", "")),
		)

		// Nothing here is forced. The acceptance is withdrawn under the work that
		// was begun on it, and the task it was of is given back.
		It("does not keep a task back from the work in progress that waits for it", func() {
			got := nextOf([]task.Event{
				startable("base", "a"), startable("work", "a", "base"), startable("urgent", "a"), prioritized("urgent", 100),
				conflicted("urgent", "base", "work"),
				act("base", task.Started), act("base", task.Closed), act("work", task.Started),
				act("base", task.Retracted), act("base", task.Stopped),
			})
			Expect(lines(got.Tasks)).To(Equal([]string{"base"}))
			Expect(got.LeftOut).To(BeEmpty())
		})

		It("keeps its place again once somebody has written the criteria of the work that holds it", func() {
			got := nextOf(events(prioritized("urgent", 5), added("bare", "nobody wrote them"), conflicted("bare", "urgent"),
				forcedOver("bare", "incomplete"), act("bare", task.Started),
				task.CriteriaEvent("bare", []task.Criterion{{Name: "c", Text: "what finishing it means"}}, "specs", "")))
			Expect(conflictsWith(got)).To(HaveKey("minor"))
		})

		It("keeps its place behind work that somebody let go ahead of what it waits for", func() {
			got := nextOf(events(prioritized("urgent", 5), task.DependEvent("running", []string{"apart"}, "specs", ""),
				task.Event{Task: "running", Kind: task.Forced, Actor: "dana", Overrides: "blocked:apart"}))
			Expect(conflictsWith(got)).To(HaveKey("minor"))
		})

		It("counts by what waits for it, as the order does", func() {
			got := nextOf(events(startable("wanted", "b", "urgent"), prioritized("wanted", 5)))
			Expect(conflictsWith(got)).To(Equal(map[string][]string{"minor": {"urgent"}}))
		})

		It("is held so past a dependency somebody waived", func() {
			got := nextOf(events(prioritized("urgent", 5), task.DependEvent("urgent", []string{"apart"}, "specs", ""),
				task.Event{Task: "urgent", Kind: task.Forced, Actor: "dana", Overrides: "blocked:apart"}))
			Expect(conflictsWith(got)).To(HaveKey("minor"))
		})

		// Each gives way to the one before it. Started now, the third would run on
		// when the second's turn comes.
		It("is the head of a chain, along which each gives way to the more urgent one", func() {
			chain := []task.Event{prioritized("urgent", 9), prioritized("minor", 5), startable("third", "a"), conflicted("third", "minor")}
			got := nextOf(events(chain...))
			Expect(lines(got.Tasks)).To(Equal([]string{"apart"}))
			Expect(conflictsWith(got)).To(Equal(map[string][]string{"minor": {"urgent"}, "third": {"minor"}}))

			got = nextOf(events(append(chain, prioritized("third", 5))...))
			Expect(lines(got.Tasks)).To(Equal([]string{"third", "apart"}), "a tie: nobody said that the second matters more")
		})

		It("keeps its place though a more urgent one held the same way goes before it", func() {
			got := nextOf(events(prioritized("urgent", 5), startable("first", "a"), prioritized("first", 9),
				conflicted("first", "running"), conflicted("first", "urgent")))
			Expect(lines(got.Tasks)).To(Equal([]string{"apart"}))
			Expect(conflictsWith(got)).To(Equal(map[string][]string{"minor": {"urgent"}}))
		})

		DescribeTable("is what a task that conflicts with it holds up",
			func(id string, want []string, more ...task.Event) {
				Expect(task.HoldsUp(task.Fold(events(append([]task.Event{prioritized("urgent", 5)}, more...)...)), id)).To(HaveExactElements(want))
			},
			Entry("one that could be started", "minor", []string{"urgent"}),
			Entry("one in progress", "minor", []string{"urgent"}, act("minor", task.Started)),
			Entry("one in progress, with nothing else in the way", "minor", []string{"urgent"},
				act("minor", task.Started), act("running", task.Closed)),
			Entry("the work that holds it now", "running", []string{"urgent"}),
			Entry("one that could be started, as it could itself", "minor", []string{"urgent"}, act("running", task.Closed)),
			Entry("not one that running work waits for", "minor", nil, task.DependEvent("running", []string{"minor"}, "specs", "")),
			Entry("not one that is as urgent", "minor", nil, prioritized("minor", 5)),
			Entry("not one that cannot start", "minor", nil, task.DependEvent("minor", []string{"apart"}, "specs", "")),
			Entry("not one whose work has merged", "minor", nil, act("minor", task.Shipped)),
			Entry("not one that is done", "minor", nil, act("minor", task.Closed)),
			Entry("not one it has no conflict with", "apart", nil),
		)
	})

	// The list is there to be started, so a task on it counts as in progress for
	// what is less urgent than the ones it keeps off.
	Describe("a task left out for one on the list", func() {
		events := func(more ...task.Event) []task.Event {
			return append([]task.Event{
				startable("low", "a"), startable("mid", "a"), startable("top", "a"),
				prioritized("top", 200), prioritized("mid", 100), conflicted("mid", "top"), conflicted("low", "mid"),
			}, more...)
		}
		keptOff := func(n task.Next) [][]string {
			out := make([][]string, 0, len(n.LeftOut))
			for _, row := range n.LeftOut {
				out = append(out, append([]string{row.ID}, row.ConflictsWith...))
			}
			return out
		}

		It("keeps a less urgent one off, before the first is started and after", func() {
			got := nextOf(events())
			Expect(lines(got.Tasks)).To(Equal([]string{"top"}))
			Expect(keptOff(got)).To(Equal([][]string{{"mid", "top"}, {"low", "mid"}}))

			got = nextOf(events(act("top", task.Started)))
			Expect(got.Tasks).To(BeEmpty())
			Expect(keptOff(got)).To(Equal([][]string{{"low", "mid"}}))
		})

		It("does so along a chain, each task of it less urgent than the one before", func() {
			got := nextOf(events(startable("lowest", "a"), prioritized("lowest", -1), conflicted("lowest", "low")))
			Expect(lines(got.Tasks)).To(Equal([]string{"top"}))
			Expect(keptOff(got)).To(Equal([][]string{{"mid", "top"}, {"low", "mid"}, {"lowest", "low"}}))
		})

		DescribeTable("keeps nobody off",
			func(more ...task.Event) {
				got := nextOf(events(more...))
				Expect(lines(got.Tasks)).To(ConsistOf("top", "low"))
			},
			Entry("that is as urgent", prioritized("low", 100)),
			Entry("while it cannot start for another reason", task.DependEvent("mid", []string{"top"}, "specs", ""), prioritized("top", 200)),
		)
	})

	// landed has merged and nobody has accepted it, and wanted waits for it. other
	// is what there is to start meanwhile.
	Describe("merged work that something waits for", func() {
		events := func(more ...task.Event) []task.Event {
			return append([]task.Event{
				startable("other", "a"), startable("landed", "a"), startable("wanted", "b", "landed"),
				prioritized("other", 50), act("landed", task.Shipped),
			}, more...)
		}
		// waits is a row's id with what waits for it behind it.
		waits := func(n task.Next) [][]string {
			var out [][]string
			for _, row := range n.Unaccepted {
				out = append(out, append([]string{row.ID}, row.WaitedForBy...))
			}
			return out
		}

		It("is named with it under what can be started, an acceptance being all it waits for", func() {
			got := nextOf(events())
			Expect(lines(got.Tasks)).To(Equal([]string{"other"}))
			Expect(waits(got)).To(Equal([][]string{{"landed", "wanted"}}))
			Expect(got.Unaccepted[0].EffectivePriority).To(BeZero())
			Expect(got.Unaccepted[0].AcceptanceWithdrawn).To(BeNil())
			Expect(got.Unaccepted[0].NoCriteria).To(BeFalse())
		})

		It("sorts by the most urgent of what waits for it, and says whose number that is", func() {
			got := nextOf(events(startable("late", "a"), act("late", task.Shipped), startable("urgent", "a", "wanted", "late"),
				prioritized("urgent", 90)))
			Expect(waits(got)).To(Equal([][]string{{"landed", "wanted"}, {"late", "urgent"}}))
			Expect(got.Unaccepted[0]).To(And(HaveField("Priority", int64(0)), HaveField("EffectivePriority", int64(90)),
				HaveField("InheritedFrom", "urgent")))
		})

		It("says who withdrew its acceptance, and why", func() {
			got := nextOf(events(act("landed", task.Started), act("landed", task.Closed), withdrawn("landed", "it leaks"),
				act("landed", task.Stopped)))
			Expect(got.Unaccepted).To(HaveLen(1))
			Expect(got.Unaccepted[0].AcceptanceWithdrawn).To(Equal(&task.Withdrawal{Actor: "dana", Reason: "it leaks"}))
		})

		It("is said to lack criteria where it does, which nobody waived", func() {
			got := nextOf(events(task.CriteriaEvent("landed", nil, "specs", "")))
			Expect(waits(got)).To(Equal([][]string{{"landed", "wanted"}}))
			Expect(got.Unaccepted[0]).To(And(HaveField("NoCriteria", true), HaveField("Waived", BeEmpty())))
		})

		It("is said to be past a dependency somebody did waive", func() {
			got := nextOf(events(task.DependEvent("landed", []string{"other"}, "specs", ""), forcedOver("landed", "blocked:other")))
			Expect(waits(got)).To(Equal([][]string{{"landed", "wanted"}}))
			Expect(got.Unaccepted[0]).To(And(HaveField("NoCriteria", false), HaveField("Waived", []string{"blocked:other"})))
		})

		// Bytes allocated are what is bounded, as a busy machine changes the time a
		// walk takes and not what it remembers of where it has been. How many
		// allocations that takes would say little: a map grows in few of them.
		It("is found at a cost that grows with the board and not with its square, and looked for only where there is any", func() {
			cost := func(n int, first ...task.Event) float64 {
				id := func(i int) string { return "T-" + strconv.Itoa(i) }
				events := append([]task.Event{startable("landed", "a")}, first...)
				for i := range n {
					on := []string{"landed"}
					for _, j := range []int{i - 1, i / 2, i - 7, i - 20} {
						if j >= 0 && j < i && !slices.Contains(on, id(j)) {
							on = append(on, id(j))
						}
					}
					events = append(events, startable(id(i), "a", on...))
				}
				b := task.Fold(events)
				Expect(task.NewNext(b, task.NextOpts{}).Unaccepted).To(HaveLen(len(first)))
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				task.NewNext(b, task.NextOpts{})
				runtime.ReadMemStats(&after)
				return float64(after.TotalAlloc - before.TotalAlloc)
			}
			merged := act("landed", task.Shipped)
			Expect(cost(800, merged)).To(BeNumerically("<", 6*cost(200, merged)), "for four times the tasks")
			Expect(cost(800)).To(BeNumerically("<", cost(800, merged)/2), "with nothing merged")
		})

		It("is asked of the tasks the tags name, and named whatever tags it has", func() {
			Expect(waits(nextOf(events(), task.Tag{Key: "unit", Value: "b"}))).To(Equal([][]string{{"landed", "wanted"}}))
			Expect(nextOf(events(), task.Tag{Key: "unit", Value: "a"}).Unaccepted).To(BeEmpty())
		})

		DescribeTable("is named where something else holds what waits for it as well, if that is the more urgent",
			func(want [][]string, more ...task.Event) {
				held := append(events(startable("begun", "a"), act("begun", task.Started)), more...)
				Expect(nextOf(held).Unaccepted).To(BeEmpty(), "nothing listed is less urgent")
				Expect(waits(nextOf(append(held, prioritized("wanted", 51))))).To(Equal(want))
			},
			Entry("a dependency", [][]string{{"landed", "wanted"}}, task.DependEvent("wanted", []string{"begun"}, "specs", "")),
			Entry("a conflict", [][]string{{"landed", "wanted"}}, conflicted("wanted", "begun")),
			Entry("missing criteria", [][]string{{"landed", "wanted"}}, task.CriteriaEvent("wanted", nil, "specs", "")),
			Entry("work in progress that waits for it", [][]string{{"landed", "wanted", "begun"}},
				task.UndependEvent("wanted", []string{"landed"}, "specs", ""), conflicted("wanted", "begun"),
				task.DependEvent("begun", []string{"landed"}, "specs", "")),
			Entry("work in progress that waits for it too, which names the task once", [][]string{{"landed", "wanted", "begun"}},
				conflicted("wanted", "begun"), task.DependEvent("begun", []string{"landed"}, "specs", "")),
		)

		It("is named first where merged work waits for merged work, the other when its turn comes", func() {
			chain := events(startable("first", "a"), act("first", task.Shipped), task.DependEvent("landed", []string{"first"}, "specs", ""))
			Expect(waits(nextOf(chain))).To(Equal([][]string{{"first", "landed"}}))
			Expect(waits(nextOf(append(chain, act("first", task.Closed))))).To(Equal([][]string{{"landed", "wanted"}}))
		})

		DescribeTable("is not named",
			func(more ...task.Event) { Expect(nextOf(events(more...)).Unaccepted).To(BeEmpty()) },
			Entry("once somebody has taken it up to accept it", act("landed", task.Started)),
			Entry("once it is accepted", act("landed", task.Started), act("landed", task.Closed)),
			Entry("while it waits for a task itself", task.DependEvent("landed", []string{"other"}, "specs", ""), prioritized("wanted", 90)),
			Entry("where somebody let the task go ahead of it", forcedOver("wanted", "blocked:landed")),
			Entry("where the task that waits is removed", removed("wanted", "not wanted")),
			Entry("where nothing waits for it", task.UndependEvent("wanted", []string{"landed"}, "specs", "")),
			Entry("where only merged work waits for it, which nobody would start", act("wanted", task.Shipped)),
		)
	})

	It("judges what a task inherits over the whole board, whatever tag was asked for", func() {
		rows := nextOf([]task.Event{
			startable("base", "a"), startable("urgent", "b", "base"), prioritized("urgent", 90),
		}, task.Tag{Key: "unit", Value: "a"}).Tasks
		Expect(lines(rows)).To(Equal([]string{"base"}))
		Expect(rows[0].EffectivePriority).To(Equal(int64(90)))
	})

	It("lists no more than it was asked for, and what it passed over on the way", func() {
		b := task.Fold([]task.Event{
			startable("T-1", "a"), startable("T-2", "a"), startable("T-3", "a"), startable("T-4", "a"),
			conflicted("T-1", "T-2"), conflicted("T-3", "T-4"),
		})
		got := task.NewNext(b, task.NextOpts{Limit: 1})
		Expect(lines(got.Tasks)).To(Equal([]string{"T-1"}))
		Expect(got.LeftOut).To(BeEmpty())
		got = task.NewNext(b, task.NextOpts{Limit: 2})
		Expect(lines(got.Tasks)).To(Equal([]string{"T-1", "T-3"}))
		Expect(lines(got.LeftOut)).To(Equal([]string{"T-2"}))
	})

	It("leaves merged work out, a start of which is how somebody takes it over to accept it", func() {
		events := []task.Event{startable("T-1", "a"), act("T-1", task.Shipped)}
		Expect(task.StartRefusals(task.Fold(events), "T-1")).To(BeEmpty())
		Expect(nextOf(events).Tasks).To(BeEmpty())
		Expect(nextOf(append(events, act("T-1", task.Started), act("T-1", task.Stopped))).Tasks).To(BeEmpty(), "taken up and given back")
	})

	It("lists a task whose waiver carries, and says what it is past", func() {
		rows := nextOf([]task.Event{
			startable("T-1", "a"), startable("T-2", "a", "T-1"),
			{Task: "T-2", Kind: task.Forced, Actor: "dana", Overrides: "blocked:T-1"},
			act("T-2", task.Started), act("T-2", task.Stopped),
		}).Tasks
		Expect(lines(rows)).To(Equal([]string{"T-1", "T-2"}))
		Expect(rows[0].Waived).To(BeEmpty())
		Expect(rows[1].Waived).To(Equal([]string{"blocked:T-1"}))
	})

	Describe("with nothing to start", func() {
		held := func(n task.Next) []string {
			out := make([]string, 0, len(n.Held))
			for i := range n.Held {
				out = append(out, n.Held[i].ID)
			}
			return out
		}

		It("says what holds the tasks nearest to a start, and leaves out the ones behind those", func() {
			got := nextOf([]task.Event{
				startable("T-1", "a"), startable("T-2", "a", "T-1"), startable("T-3", "a", "T-2"),
				added("T-4", "nobody has said what it means"), startable("T-5", "a"), act("T-5", task.Shipped),
				act("T-1", task.Started),
			})
			Expect(got.Tasks).To(BeEmpty())
			Expect(held(got)).To(Equal([]string{"T-1", "T-2", "T-4", "T-5"}))
			Expect(got.Held[1].BlockedOn).To(Equal([]string{"T-1"}))
		})

		It("names the tasks of a loop, which wait on nothing else", func() {
			got := nextOf([]task.Event{startable("T-1", "a", "T-2"), startable("T-2", "a", "T-1"), startable("T-3", "a", "T-2")})
			Expect(held(got)).To(Equal([]string{"T-1", "T-2"}))
		})

		It("answers about the tasks asked for, what holds them being outside or not", func() {
			got := nextOf([]task.Event{
				startable("T-1", "a"), act("T-1", task.Started), startable("T-2", "a", "T-1"), startable("T-3", "b", "T-2"),
			}, task.Tag{Key: "unit", Value: "b"})
			Expect(held(got)).To(Equal([]string{"T-3"}))
		})

		It("says nothing of it where there is something to start", func() {
			Expect(nextOf([]task.Event{startable("T-1", "a"), added("T-2", "a draft")}).Held).To(BeEmpty())
		})
	})

	Describe("the text", func() {
		text := func(opts task.NextOpts, events ...task.Event) string {
			GinkgoHelper()
			l, _ := seeded(logRepo(), events...)
			read, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			opts.Output = task.OutputText
			opts.Freshness, err = task.ReadFreshness(l, read)
			Expect(err).NotTo(HaveOccurred())
			var out bytes.Buffer
			Expect(task.WriteNext(&out, task.Fold(read), opts)).To(Succeed())
			return out.String()
		}

		It("opens with the task to start first, its id at the front of the line", func() {
			Expect(text(task.NextOpts{},
				startable("urgent", "a", "base"), startable("base", "a"), startable("other", "a"), startable("T-9", "a"),
				prioritized("urgent", 90), prioritized("other", 5), conflicted("T-9", "other"),
			)).To(HavePrefix(
				"base   90  the work of base   for urgent, its own is 0\n" +
					"other   5  the work of other\n" +
					"\nleft out, each conflicting with a task that goes first\n" +
					"  T-9  0  the work of T-9  conflicts with other\n" +
					"\norigin  "))
		})

		It("ends with the merged work to accept, and what was wrong with it", func() {
			Expect(text(task.NextOpts{},
				startable("other", "a"), startable("landed", "a"), startable("V-3", "a"), startable("wanted", "a", "landed", "V-3"),
				prioritized("wanted", 90), act("landed", task.Shipped), act("V-3", task.Shipped),
				task.CriteriaEvent("landed", nil, "specs", ""),
				act("V-3", task.Started), act("V-3", task.Closed), withdrawn("V-3", "it \x1b[31mleaks"), act("V-3", task.Stopped),
			)).To(HavePrefix(
				"other  0  the work of other\n" +
					"\nmerged, to be taken up with start and accepted with close, or reworked where the acceptance was withdrawn\n" +
					"  landed  90  the work of landed  for wanted, its own is 0  waited for by wanted  no criteria, so write them first\n" +
					"  V-3     90  the work of V-3     for wanted, its own is 0  waited for by wanted" +
					`  acceptance withdrawn by dana: "it \x1b[31mleaks"` + "\n" +
					"\norigin  "))
		})

		It("says there is nothing, and why", func() {
			Expect(text(task.NextOpts{},
				startable("T-1", "a"), startable("T-2", "a", "T-1"), added("T-3", "a draft"),
				task.Event{Task: "T-1", Kind: task.Started, Actor: "sam"},
			)).To(HavePrefix(
				"nothing to start\n" +
					"\nnearest to a start\n" +
					"  T-1  in_progress  the work of T-1  sam\n" +
					"  T-2  blocked      the work of T-2  waits on T-1\n" +
					"  T-3  draft        a draft          no criteria\n" +
					"\norigin  "))
			Expect(text(task.NextOpts{}, startable("T-1", "a"), act("T-1", task.Closed))).
				To(HavePrefix("nothing to start: the board holds no unfinished task\n\norigin"))
			Expect(text(task.NextOpts{Tags: []task.Tag{{Key: "unit", Value: "z"}}}, startable("T-1", "a"))).
				To(HavePrefix("nothing to start: no unfinished task carries unit=\"z\"\n\norigin"))
		})

		It("counts the held tasks past the first ten", func() {
			var events []task.Event
			for i := range 13 {
				events = append(events, added("T-"+strconv.Itoa(i), "a draft"))
			}
			got := text(task.NextOpts{}, events...)
			Expect(got).To(ContainSubstring("  T-9  draft"))
			Expect(got).NotTo(ContainSubstring("  T-10"))
			Expect(got).To(ContainSubstring("  and 3 more, which status --detail lists\n"))
		})
	})

	// The two verbs answer one question, and an agent that is handed a task the
	// gate refuses goes back to choosing for itself. The boards are folded from
	// events and not written by the verbs, so they hold what a merge by hand can
	// leave as well: loops, and overrides of anything.
	Describe("against the start gate, over generated boards", func() {
		var l *task.Log
		var before task.Folded

		BeforeEach(func() {
			l, before = seeded(logRepo())
			Expect(l.AppendAt(l.Tip(), added("A", "a task"))).To(Succeed())
		})

		// refusal is one name a gate answered with, in its two halves.
		type refusal struct{ kind, subject string }
		// The gates themselves, asked for real. An act one lets through goes on to
		// append at a tip the log has moved on from, which writes nothing. Every
		// refusal ends with its name in parentheses, and those are what is returned.
		names := func(err error) []refusal {
			GinkgoHelper()
			Expect(err).To(Or(MatchError(task.ErrRefused), MatchError(task.ErrLostRace)))
			var out []refusal
			if errors.Is(err, task.ErrRefused) {
				for _, name := range regexp.MustCompile(`\(([a-z]+)(?::([^)]*))?\)`).FindAllStringSubmatch(err.Error(), -1) {
					out = append(out, refusal{kind: name[1], subject: name[2]})
				}
				Expect(out).NotTo(BeEmpty(), err.Error())
			}
			return out
		}
		atStart := func(b task.Board, id string) []refusal {
			GinkgoHelper()
			_, err := task.Start(l, task.NewFolded(before.Tip(), b), id, "dana", "")
			return names(err)
		}
		atClose := func(b task.Board, id string) []refusal {
			GinkgoHelper()
			_, err := task.Close(l, task.NewFolded(before.Tip(), b), id, "dana", nil, "")
			return names(err)
		}
		other := func(kind string) func(refusal) bool { return func(r refusal) bool { return r.kind != kind } }
		lets := func(b task.Board, id string) bool { return len(atStart(b, id)) == 0 }
		// endless is work in progress that no set of answers gets accepted.
		endless := func(b task.Board, id string) bool { return slices.ContainsFunc(atClose(b, id), other("uncovered")) }
		waited := func(r refusal) bool { return r.kind == "blocked" || r.kind == "undeclared" }
		// needing says of one board what has to be done before a task can be, by what
		// the gates name and through others: where a conflict refuses the start,
		// that is whatever refuses the close of the work it names. Nobody is going
		// to do a removed one, so what that waited for is not needed for it.
		needing := func(b task.Board) func(id string) map[string]bool {
			direct := map[string][]string{}
			asked := func(id string) []string {
				GinkgoHelper()
				if on, known := direct[id]; known {
					return on
				}
				var named []refusal
				switch b.Status(id) {
				case task.StatusRemoved:
				case task.StatusInProgress:
					named = atClose(b, id)
				default:
					named = atStart(b, id)
					for _, r := range slices.Clone(named) {
						if r.kind == "conflict" {
							named = append(named, atClose(b, r.subject)...)
						}
					}
				}
				direct[id] = nil
				for _, r := range named {
					if waited(r) {
						direct[id] = append(direct[id], r.subject)
					}
				}
				return direct[id]
			}
			return func(id string) map[string]bool {
				GinkgoHelper()
				out := map[string]bool{}
				for reach := []string{id}; len(reach) > 0; reach = reach[1:] {
					for _, on := range asked(reach[0]) {
						if !out[on] {
							out[on] = true
							reach = append(reach, on)
						}
					}
				}
				return out
			}
		}
		inProgress := func(b task.Board, ids []string) []string {
			return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return b.Status(id) != task.StatusInProgress })
		}
		// conflictsAlone is whether a task could start but for conflicts with work
		// in progress, all of which can end.
		conflictsAlone := func(b task.Board, id string) bool {
			GinkgoHelper()
			return b.Status(id) != task.StatusShipped &&
				!slices.ContainsFunc(atStart(b, id), other("conflict")) &&
				!slices.ContainsFunc(inProgress(b, conflictsOf(b, id)), func(with string) bool { return endless(b, with) })
		}

		It("lists what a start is let through for, in an order that can be started as it stands", func() {
			seen := map[string]int{}
			for seed := range uint64(400) {
				events := generated(rand.New(rand.NewPCG(seed, 7)))
				b := task.Fold(events)
				got, needs := nextOf(events), needing(b)

				var can []string
				for _, id := range b.IDs() {
					if b.Status(id) != task.StatusShipped && lets(b, id) {
						can = append(can, id)
					}
				}
				Expect(append(lines(got.Tasks), lines(got.LeftOut)...)).To(ConsistOf(can), "board %d", seed)

				// Started from the top, a line at a time, each line is let through and
				// the list is what it was without it.
				on := slices.Clone(events)
				for i, id := range lines(got.Tasks) {
					Expect(lets(task.Fold(on), id)).To(BeTrue(), "board %d: %s, after the ones above it", seed, id)
					on = append(on, act(id, task.Started))
					Expect(lines(nextOf(on).Tasks)).To(Equal(lines(got.Tasks)[i+1:]), "board %d: once %s is started", seed, id)
				}
				// Started as a whole, it leaves nobody waiting for a less urgent one.
				all := task.Fold(on)
				for _, id := range lines(got.Tasks) {
					for _, with := range conflictsOf(all, id) {
						if !all.Declares(with) || mostUrgent(b, with) <= mostUrgent(b, id) {
							continue
						}
						Expect(conflictsAlone(all, with)).To(BeFalse(), "board %d: %s would wait for %s", seed, with, id)
						seen["overtaken"]++
					}
				}
				for _, row := range got.LeftOut {
					Expect(row.ConflictsWith).NotTo(BeEmpty(), "board %d: %s", seed, row.ID)
					for _, with := range row.ConflictsWith {
						if slices.Contains(lines(got.Tasks), with) {
							continue
						}
						Expect(mostUrgent(b, with)).To(BeNumerically(">", mostUrgent(b, row.ID)), "board %d: %s for %s", seed, row.ID, with)
						Expect(conflictsAlone(b, with)).To(BeTrue(), "board %d: %s for %s", seed, row.ID, with)
						seen["held back"]++
						if lets(b, with) {
							seen["held back for one left out"]++
						}
					}
				}
				if len(got.Tasks) == 0 && slices.ContainsFunc(b.OnBoard(), func(id string) bool { return b.Status(id) != task.StatusDone }) {
					Expect(got.Held).NotTo(BeEmpty(), "board %d", seed)
					seen["held"]++
				}

				for _, rows := range [][]task.NextRow{got.Tasks, got.LeftOut} {
					Expect(slices.IsSortedFunc(rows, func(x, y task.NextRow) int {
						return cmp.Or(cmp.Compare(y.EffectivePriority, x.EffectivePriority),
							cmp.Compare(addedAt(events, x.ID), addedAt(events, y.ID)))
					})).To(BeTrue(), "board %d", seed)
					for i := range rows {
						Expect(rows[i].EffectivePriority).To(Equal(mostUrgent(b, rows[i].ID)), "board %d: %s", seed, rows[i].ID)
						if from := rows[i].InheritedFrom; from != "" {
							def, _ := b.Def(from)
							Expect(def.Priority).To(Equal(rows[i].EffectivePriority), "board %d: %s", seed, rows[i].ID)
							seen["inherited"]++
						}
						seen["waived"] += len(rows[i].Waived)
					}
				}
				seen["listed"] += len(got.Tasks)
				seen["left out"] += len(got.LeftOut)

				// Nothing a more urgent task needs stands behind a less urgent one
				// that it does not need. Its own number is what is asked by, which no
				// rule has worked out.
				for _, urgent := range b.OnBoard() {
					def, _ := b.Def(urgent)
					lesser := func(row task.NextRow) bool { return row.EffectivePriority < def.Priority }
					if b.Status(urgent) == task.StatusDone || !slices.ContainsFunc(slices.Concat(got.Tasks, got.LeftOut), lesser) {
						continue
					}
					needed := needs(urgent)
					for i, row := range got.Tasks {
						if !lesser(row) || needed[row.ID] {
							continue
						}
						for _, behind := range lines(got.Tasks)[i+1:] {
							Expect(needed).NotTo(HaveKey(behind), "board %d: %s waits for %s, behind %s", seed, urgent, behind, row.ID)
						}
						for _, ahead := range lines(got.Tasks)[:i] {
							if !needed[ahead] {
								continue
							}
							seen["needed first"]++
							if own, _ := b.Def(ahead); own.Priority <= row.EffectivePriority && len(b.Unresolved(urgent)) == 0 {
								seen["needed first through a conflict"]++
							}
						}
					}
					for _, row := range got.LeftOut {
						if !needed[row.ID] {
							continue
						}
						for _, with := range row.ConflictsWith {
							Expect(mostUrgent(b, with)).To(BeNumerically(">=", def.Priority),
								"board %d: %s waits for %s, left out for %s", seed, urgent, row.ID, with)
						}
					}
				}

				// The merged work named is what waits for nothing else itself, and
				// what a task waits for that is more urgent than all of the list or
				// that nothing but such work keeps from a start.
				accept := map[string]bool{}
				landed := slices.ContainsFunc(b.IDs(), func(id string) bool { return b.Status(id) == task.StatusShipped })
				for _, id := range b.IDs() {
					if s := b.Status(id); !landed || s == task.StatusDone || s == task.StatusRemoved {
						continue
					}
					needed := needs(id)
					merged := slices.DeleteFunc(slices.Collect(maps.Keys(needed)), func(on string) bool { return b.Status(on) != task.StatusShipped })
					urgent := len(got.Tasks) == 0 || mostUrgent(b, id) > got.Tasks[0].EffectivePriority
					alone := b.Status(id) != task.StatusShipped && len(merged) == len(needed) && !slices.ContainsFunc(atStart(b, id), other("blocked"))
					for _, on := range merged {
						if (urgent || alone) && !slices.ContainsFunc(atStart(b, on), waited) {
							accept[on] = true
							if len(got.Tasks) > 0 && urgent {
								seen["an acceptance before all of the list"]++
							}
							if len(got.Tasks) > 0 && !urgent {
								seen["an acceptance alone"]++
							}
						}
					}
				}
				Expect(lines(got.Unaccepted)).To(ConsistOf(slices.Collect(maps.Keys(accept))), "board %d", seed)
				for _, row := range got.Unaccepted {
					Expect(row.WaitedForBy).NotTo(BeEmpty(), "board %d: %s", seed, row.ID)
					for _, waiting := range row.WaitedForBy {
						Expect(needs(waiting)).To(HaveKey(row.ID), "board %d: %s for %s", seed, row.ID, waiting)
					}
					// A start and a close with an answer to each criterion accept it, or
					// the want of criteria is all that either refuses it over.
					st := b.State(row.ID)
					for _, name := range row.Waived {
						Expect(st.ForcedOver).To(ContainElement(name), "board %d: %s", seed, row.ID)
					}
					if row.NoCriteria {
						Expect(atStart(b, row.ID)).To(Equal([]refusal{{kind: "incomplete"}}), "board %d: %s", seed, row.ID)
						seen["merged without criteria"]++
						continue
					}
					Expect(lets(b, row.ID)).To(BeTrue(), "board %d: %s", seed, row.ID)
					begun := task.Fold(append(slices.Clone(events), act(row.ID, task.Started)))
					Expect(endless(begun, row.ID)).To(BeFalse(), "board %d: %s", seed, row.ID)
					seen["merged and acceptable"]++
				}

				// A tag and a limit take lines off the list and change none.
				mine := nextOf(events, task.Tag{Key: "unit", Value: "a"})
				Expect(lines(mine.Tasks)).To(Equal(lines(slices.DeleteFunc(slices.Clone(got.Tasks), func(r task.NextRow) bool {
					return r.Tags["unit"] != "a"
				}))), "board %d", seed)
				short := task.NewNext(b, task.NextOpts{Limit: 2})
				Expect(short.Tasks).To(Equal(got.Tasks[:min(2, len(got.Tasks))]), "board %d", seed)
				Expect(short.Unaccepted).To(Equal(got.Unaccepted), "board %d", seed)
			}
			AddReportEntry("reached", seen)
			for _, what := range []string{
				"listed", "left out", "held back", "held back for one left out", "overtaken", "inherited", "waived", "held",
				"needed first", "needed first through a conflict", "an acceptance before all of the list", "an acceptance alone",
				"merged without criteria", "merged and acceptable",
			} {
				Expect(seen[what]).To(BeNumerically(">", 5), "the boards have to reach %q", what)
			}
		})

		// Whoever does only what the list says must come to the end of the work, or
		// to a board on which the gate lets nothing start either.
		It("is never empty for good while a task could be started", func() {
			seen := map[string]int{}
			for seed := range uint64(600) {
				events := generated(rand.New(rand.NewPCG(seed, 11)))
				for {
					b, got := task.Fold(events), nextOf(events)
					if len(got.Tasks) > 0 {
						events = append(events, act(got.Tasks[0].ID, task.Started))
						continue
					}
					// Nothing to start: somebody finishes something, if anything in
					// progress can be finished.
					ends := slices.DeleteFunc(inProgress(b, b.IDs()), func(id string) bool { return endless(b, id) })
					if len(ends) == 0 {
						Expect(got.LeftOut).To(BeEmpty(), "board %d", seed)
						for _, id := range inProgress(b, b.IDs()) {
							for _, r := range atClose(b, id) {
								seen["work held by "+r.kind]++
							}
						}
						break
					}
					if len(got.LeftOut) > 0 {
						seen["a slot idle for now"]++
					}
					events = append(events, act(ends[0], task.Closed))
				}
			}
			for _, what := range []string{"work held by blocked", "work held by incomplete", "a slot idle for now"} {
				Expect(seen[what]).To(BeNumerically(">", 5), "the boards have to reach %q", what)
			}
		})
	})
})
