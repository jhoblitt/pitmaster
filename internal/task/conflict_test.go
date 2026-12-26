package task_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"sync"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// conflicted is a conflict declared on id, and unconflicted one dropped there.
func conflicted(id string, with ...string) task.Event {
	return task.ConflictEvent(id, with, "specs", "")
}

func unconflicted(id string, with ...string) task.Event {
	return task.UnconflictEvent(id, with, "specs", "")
}

// conflictsOf is the conflicts one task's definition holds.
func conflictsOf(b task.Board, id string) []string {
	GinkgoHelper()
	def, declared := b.Def(id)
	Expect(declared).To(BeTrue(), "the board holds %s", id)
	return def.Conflicts
}

// folded is the log's board as it stands.
func folded(l *task.Log) task.Folded {
	GinkgoHelper()
	d, err := task.FoldLog(l)
	Expect(err).NotTo(HaveOccurred())
	return d
}

// pair is two tasks that change the same code: startable, waiting on nothing,
// and declared to conflict on the first alone.
func pair(more ...task.Event) []task.Event {
	return append([]task.Event{withCriteria("V-27", "c"), withCriteria("V-28", "c"), conflicted("V-27", "V-28")}, more...)
}

var _ = Describe("a conflict", func() {
	Describe("the event", func() {
		It("round-trips at the version that has a rule for it", func() {
			for _, e := range []task.Event{conflicted("V-27", "V-28", "V-30"), unconflicted("V-27", "V-28")} {
				line, err := e.Encode()
				Expect(err).NotTo(HaveOccurred())
				Expect(string(line)).To(ContainSubstring(`"v":4`), "an older binary has to be told to stop")

				back, err := task.Decode(line)
				Expect(err).NotTo(HaveOccurred())
				Expect(back).To(Equal(e))
				Expect(back.ID()).To(Equal(e.ID()))
			}
		})

		It("is identified by the tasks it names and by how they are cut", func() {
			ids := map[string]bool{}
			for _, with := range [][]string{nil, {"V-28"}, {"V-30"}, {"V-28", "V-30"}, {"V-30", "V-28"}, {"V-28V-30"}} {
				ids[conflicted("V-27", with...).ID()] = true
			}
			Expect(ids).To(HaveLen(6))
		})

		It("is refused where it names something that is not a task id", func() {
			_, err := task.Decode([]byte(`{"v":4,"task":"V-27","kind":"conflicted","conflicts":["V 28"]}`))
			Expect(err).To(MatchError(ContainSubstring("shell splits")))
		})
	})

	Describe("the fold", func() {
		It("puts it on both tasks, whichever it was declared on, in the board's spelling", func() {
			b := task.Fold([]task.Event{withCriteria("V-27", "c"), withCriteria("V-28", "c"), conflicted("v-28", "v-27")})
			Expect(conflictsOf(b, "V-27")).To(Equal([]string{"V-28"}))
			Expect(conflictsOf(b, "V-28")).To(Equal([]string{"V-27"}))
		})

		It("holds a conflict declared from both ends once", func() {
			b := task.Fold(pair(conflicted("V-28", "V-27")))
			Expect(conflictsOf(b, "V-27")).To(Equal([]string{"V-28"}))
			Expect(conflictsOf(b, "V-28")).To(Equal([]string{"V-27"}))
		})

		It("drops it from both, whichever end drops it", func() {
			for _, drop := range []task.Event{unconflicted("V-27", "V-28"), unconflicted("v-28", "v-27")} {
				b := task.Fold(pair(drop))
				Expect(conflictsOf(b, "V-27")).To(BeEmpty())
				Expect(conflictsOf(b, "V-28")).To(BeEmpty())
			}
		})

		It("leaves the other conflicts of both alone", func() {
			b := task.Fold(pair(withCriteria("V-30", "c"), conflicted("V-30", "V-27", "V-28"), unconflicted("V-28", "V-27")))
			Expect(conflictsOf(b, "V-27")).To(Equal([]string{"V-30"}))
			Expect(conflictsOf(b, "V-28")).To(Equal([]string{"V-30"}))
		})

		// No verb writes one of these. A log is a branch people push to, and the
		// fold is total over it.
		It("invents no task for an end nothing has added, and no conflict of a task with itself", func() {
			b := task.Fold([]task.Event{withCriteria("V-27", "c"), conflicted("V-27", "BC-99", "V-27")})
			Expect(b.IDs()).To(Equal([]string{"V-27"}))
			Expect(conflictsOf(b, "V-27")).To(Equal([]string{"bc-99"}), "nothing says how it is spelled")
			Expect(b.Status("V-27")).To(Equal(task.StatusReady), "nobody has it in progress")
		})
	})

	Describe("what holds a task", func() {
		// The two are one rule, so every row asks both: what status calls ready
		// has to be what start lets go.
		DescribeTable("is a task it conflicts with that is in progress, and nothing else",
			func(held bool, more ...task.Event) {
				b := task.Fold(pair(more...))
				if held {
					Expect(b.Status("V-28")).To(Equal(task.StatusBlocked))
					Expect(b.Contending("v-28")).To(Equal([]string{"V-27"}))
					Expect(refusalNames(task.StartRefusals(b, "V-28"))).To(Equal([]string{"conflict:V-27"}))
					return
				}
				Expect(b.Status("V-28")).To(Equal(task.StatusReady))
				Expect(b.Contending("V-28")).To(BeEmpty())
				Expect(task.StartRefusals(b, "V-28")).To(BeEmpty())
			},
			Entry("one nobody has started", false),
			Entry("one in progress", true, act("V-27", task.Started)),
			Entry("one given back", false, act("V-27", task.Started), act("V-27", task.Stopped)),
			Entry("one whose work merged", false, act("V-27", task.Started), act("V-27", task.Shipped)),
			Entry("one accepted", false, act("V-27", task.Started), act("V-27", task.Closed)),
			Entry("one whose acceptance was withdrawn", true,
				act("V-27", task.Started), act("V-27", task.Closed), act("V-27", task.Retracted)),
			Entry("one whose acceptance was withdrawn after its work merged", false,
				act("V-27", task.Started), act("V-27", task.Shipped), act("V-27", task.Closed), act("V-27", task.Retracted)),
			Entry("one removed", false, removed("V-27", "not wanted")),
			Entry("one it no longer conflicts with", false,
				act("V-27", task.Started), unconflicted("V-28", "V-27")),
		)

		It("holds in either direction, though it was declared on one", func() {
			b := task.Fold(pair(act("V-28", task.Started)))
			Expect(refusalNames(task.StartRefusals(b, "V-27"))).To(Equal([]string{"conflict:V-28"}))
			Expect(b.Status("V-27")).To(Equal(task.StatusBlocked))
		})

		It("says which task and who has it", func() {
			b := task.Fold(pair(task.Event{Task: "V-27", Kind: task.Started, Actor: "dana"}))
			refusals := task.StartRefusals(b, "V-28")
			Expect(refusals).To(HaveLen(1))
			Expect(refusals[0].Msg).To(Equal("V-28 conflicts with V-27, which is in progress under dana"))
		})

		It("is reported beside a dependency that holds the same task, each on its own", func() {
			b := task.Fold([]task.Event{
				withCriteria("V-27", "c"), withCriteria("V-3", "c"), depending("V-28", "V-3"),
				conflicted("V-28", "V-27"), act("V-27", task.Started),
			})
			Expect(refusalNames(task.StartRefusals(b, "V-28"))).To(Equal([]string{"blocked:V-3", "conflict:V-27"}))

			t := task.NewTask(b, "V-28")
			Expect(t.BlockedOn).To(Equal([]string{"V-3"}))
			Expect(t.BlockedByConflict).To(Equal([]string{"V-27"}))
		})

		It("leaves a task nobody has written criteria for a draft", func() {
			b := task.Fold([]task.Event{
				withCriteria("V-27", "c"), added("V-28", "unwritten"), conflicted("V-28", "V-27"), act("V-27", task.Started),
			})
			Expect(b.Status("V-28")).To(Equal(task.StatusDraft))
		})

		// Its work has landed, and a start is how it comes to be accepted. The other
		// way round is as for any task in progress: whoever has it may be putting it
		// right, which nothing on the board tells apart from accepting it.
		It("is not asked of work that has merged, which a start takes up to accept", func() {
			merged := []task.Event{act("V-27", task.Started), act("V-27", task.Shipped)}
			beside := task.Fold(pair(append(merged, act("V-28", task.Started))...))
			Expect(task.StartRefusals(beside, "V-27")).To(BeEmpty())

			taken := task.Fold(pair(append(merged, act("V-27", task.Started))...))
			Expect(refusalNames(task.StartRefusals(taken, "V-28"))).To(Equal([]string{"conflict:V-27"}))
		})

		It("is not asked of it either where somebody took it up and gave it back", func() {
			b := task.Fold(pair(act("V-27", task.Started), act("V-27", task.Shipped), act("V-28", task.Started),
				act("V-27", task.Started), act("V-27", task.Stopped)))
			Expect(task.StartRefusals(b, "V-27")).To(BeEmpty())
		})

		// The status does not say it for good and nothing takes a merge back. The
		// removal is one the verb refuses, and a log something else wrote can hold.
		It("is not asked of it where the status has moved on from shipped", func() {
			merged := func(more ...task.Event) task.Board {
				return task.Fold(pair(append([]task.Event{
					act("V-27", task.Shipped), act("V-28", task.Started),
					removed("V-27", "r"), restored("V-27"), withCriteria("V-3", "c"),
				}, more...)...))
			}
			b := merged()
			Expect(task.StartRefusals(b, "V-27")).To(BeEmpty())
			Expect(b.Status("V-27")).To(Equal(task.StatusReady))

			b = merged(task.DependEvent("V-27", []string{"V-3"}, "specs", ""))
			Expect(refusalNames(task.StartRefusals(b, "V-27"))).To(Equal([]string{"blocked:V-3"}))
			Expect(b.Status("V-27")).To(Equal(task.StatusBlocked))
			Expect(task.NewTask(b, "V-27").BlockedOn).To(Equal([]string{"V-3"}))
			Expect(task.NewTask(b, "V-27").BlockedByConflict).To(BeEmpty())
			Expect(rendered(b, task.RenderOpts{Output: task.OutputYAML})).NotTo(ContainSubstring("blocked_by_conflict"))
		})

		// Acceptance is how a task stops being in progress, so holding it back
		// for a conflict would keep both of them there.
		It("is not asked at a close", func() {
			b := task.Fold(pair(act("V-28", task.Started), act("V-27", task.Started)))
			Expect(refusalNames(task.CloseRefusals(b, "V-27", nil))).NotTo(ContainElement(HavePrefix("conflict")))
		})
	})

	Describe("start", func() {
		var repo string

		BeforeEach(func() { repo = logRepo() })

		It("is refused, and --force waives it and records the override", func() {
			l, d := seeded(repo, pair(act("V-27", task.Started))...)
			before := l.Tip()
			err := gateStart(l, d, "V-28", "sam")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("(conflict:V-27)")))
			Expect(l.Tip()).To(Equal(before))

			Expect(task.Start(l, d, "V-28", "sam", "they touch different halves of the file")).
				To(Equal([]string{"conflict:V-27"}))
			b := folded(l).Board()
			Expect(b.Status("V-28")).To(Equal(task.StatusInProgress))
			Expect(b.State("V-28").ForcedOver).To(Equal([]string{"conflict:V-27"}))
			Expect(task.Unlapsed(b, "V-28")).To(BeEmpty(), "the one start it covered has landed")
		})

		It("accepts merged work while the other is in progress", func() {
			l, d := seeded(repo, pair(act("V-27", task.Started), act("V-27", task.Shipped), act("V-28", task.Started))...)
			Expect(gateStart(l, d, "V-27", "dana")).To(Succeed())
			Expect(task.Stop(l, folded(l), "V-27", "dana", "somebody else will accept it")).To(Succeed())
			Expect(gateStart(l, folded(l), "V-27", "robin")).To(Succeed())
			Expect(gateClose(l, folded(l), "V-27", "robin", []task.Result{{Criterion: "c", Data: map[string]any{"exit": 0}}})).To(Succeed())
			Expect(folded(l).Board().Status("V-28")).To(Equal(task.StatusInProgress))
		})

		// What was waived is that the two overlap this once. Whoever takes the
		// task over, or takes the other one up again, makes their own decision.
		It("asks again at the next start, whatever was waived at the last", func() {
			l, d := seeded(repo, pair(act("V-27", task.Started))...)
			Expect(task.Start(l, d, "V-28", "sam", "different halves")).Error().NotTo(HaveOccurred())
			Expect(task.Stop(l, folded(l), "V-28", "sam", "handing it over")).To(Succeed())
			Expect(gateStart(l, folded(l), "V-28", "robin")).To(MatchError(ContainSubstring("(conflict:V-27)")))
			Expect(gateStart(l, folded(l), "V-28", "sam")).To(MatchError(ContainSubstring("(conflict:V-27)")),
				"nor does it cover whoever recorded it")
		})

		It("asks again where the other task is in progress under a new claim", func() {
			l, d := seeded(repo, pair(act("V-27", task.Started))...)
			Expect(task.Start(l, d, "V-28", "sam", "different halves")).Error().NotTo(HaveOccurred())
			Expect(task.Stop(l, folded(l), "V-28", "sam", "handing it over")).To(Succeed())
			Expect(task.Stop(l, folded(l), "V-27", "specs", "handing it over")).To(Succeed())
			Expect(gateStart(l, folded(l), "V-27", "dana")).To(Succeed())
			Expect(gateStart(l, folded(l), "V-28", "sam")).To(MatchError(ContainSubstring("(conflict:V-27)")))
		})

		// Each of the two decisions is right by the board it was made against, and
		// both landing is the one outcome a conflict forbids. The compare-and-swap
		// is what refuses the second.
		It("lets one of two starts made against the same reading land", func() {
			l, d := seeded(repo, pair()...)
			other, err := task.OpenLog(repo, task.BranchRef(task.DefaultBranch))
			Expect(err).NotTo(HaveOccurred())
			otherFolded := folded(other)

			Expect(gateStart(l, d, "V-27", "dana")).To(Succeed())
			Expect(gateStart(other, otherFolded, "V-28", "sam")).To(MatchError(task.ErrLostRace))
			Expect(folded(l).Board().Status("V-28")).To(Equal(task.StatusBlocked))

			again := gateStart(other, folded(other), "V-28", "sam")
			Expect(again).To(MatchError(task.ErrRefused), "read again, the board has the other's start in it")
			Expect(again).To(MatchError(ContainSubstring("(conflict:V-27)")))
		})

		It("never has both in progress, however the two race", func() {
			seeded(repo, pair()...)
			ids := []string{"V-27", "V-28"}
			errs := make([]error, len(ids))
			ready := make(chan struct{})
			var group sync.WaitGroup
			for i, id := range ids {
				group.Go(func() {
					<-ready
					l, err := task.OpenLog(repo, task.BranchRef(task.DefaultBranch))
					if err != nil {
						errs[i] = err
						return
					}
					d, err := task.FoldLog(l)
					if err != nil {
						errs[i] = err
						return
					}
					errs[i] = gateStart(l, d, id, "racer")
				})
			}
			close(ready)
			group.Wait()

			won := slices.DeleteFunc(slices.Clone(errs), func(err error) bool { return err != nil })
			Expect(won).To(HaveLen(1), "%v", errs)
			lost := errors.Join(errs...)
			Expect(errors.Is(lost, task.ErrLostRace) || errors.Is(lost, task.ErrRefused)).To(BeTrue(), "%v", lost)
		})
	})

	Describe("declaring one", func() {
		var repo string

		BeforeEach(func() { repo = logRepo() })

		declare := func(l *task.Log, id string, with ...string) error {
			_, err := task.Conflict(l, folded(l), id, with, "dana", "", "")
			return err
		}

		DescribeTable("is refused where there is no conflict to declare, which no force reaches",
			func(id string, with []string, want string) {
				l, d := seeded(repo, pair(withCriteria("V-30", "c"), withCriteria("V-31", "c"), removed("V-31", "not wanted"))...)
				before := l.Tip()
				_, err := task.Conflict(l, d, id, with, "dana", "", "waive it anyway")
				Expect(err).To(MatchError(task.ErrRejected))
				Expect(err).To(MatchError(ContainSubstring(want)))
				Expect(l.Tip()).To(Equal(before))
			},
			Entry("a task with itself", "V-27", []string{"v-27"}, "cannot conflict with itself"),
			Entry("an id nothing declares", "V-27", []string{"BC-99"}, "no definition declares"),
			Entry("on an id nothing declares", "BC-99", []string{"V-27"}, "holds no task"),
			Entry("with a removed task", "V-27", []string{"V-31"}, "V-31 was removed"),
			Entry("on a removed task", "V-31", []string{"V-27"}, "V-31 was removed"),
			Entry("one declared already", "V-27", []string{"v-28"}, "already conflicts with V-28"),
			Entry("one declared already, on the other task", "V-28", []string{"V-27"}, "already conflicts with V-27"),
			Entry("one named twice in the act", "V-30", []string{"V-27", "v-27"}, "already conflicts with V-27"),
			Entry("a good one beside a bad one", "V-30", []string{"V-27", "BC-99"}, "no definition declares"),
		)

		// A batch is judged event by event, and each has to find what the one
		// before it left on the other task.
		It("is found from the other end by a later event of the same batch", func() {
			b := task.Fold([]task.Event{withCriteria("V-27", "c"), withCriteria("V-28", "c")})
			Expect(b.Validate([]task.Event{conflicted("V-27", "V-28"), conflicted("V-28", "V-27")})).
				To(MatchError(ContainSubstring("already conflicts with V-27")))
			Expect(b.Validate([]task.Event{
				conflicted("V-27", "V-28"), unconflicted("V-28", "V-27"), conflicted("V-27", "V-28"),
			})).To(Succeed())
		})

		It("closes no cycle, a conflict being no order", func() {
			l, _ := seeded(repo, withCriteria("V-27", "c"), depending("V-28", "V-27"), depending("V-29", "V-28"))
			Expect(declare(l, "V-27", "V-28", "V-29")).To(Succeed())
			Expect(declare(l, "V-28", "V-29")).To(Succeed())
			Expect(folded(l).Board().Cycles()).To(BeEmpty())
		})

		It("does not keep either task from being removed", func() {
			l, _ := seeded(repo, pair()...)
			Expect(task.Remove(l, folded(l), "V-28", "dana", "a duplicate")).To(Succeed())
			Expect(task.Remove(l, folded(l), "V-27", "dana", "a duplicate")).To(Succeed())
		})

		Describe("between two tasks both in progress", func() {
			It("is refused as broken on arrival, from either end, and --force records that", func() {
				l, _ := seeded(repo, withCriteria("V-27", "c"), withCriteria("V-28", "c"),
					act("V-27", task.Started), act("V-28", task.Started))
				before := l.Tip()
				for _, ends := range [][2]string{{"V-27", "V-28"}, {"V-28", "V-27"}} {
					err := declare(l, ends[0], ends[1])
					Expect(err).To(MatchError(task.ErrRefused))
					Expect(err).To(MatchError(ContainSubstring("(violated:" + ends[1] + ")")))
				}
				Expect(l.Tip()).To(Equal(before))

				Expect(task.Conflict(l, folded(l), "V-27", []string{"V-28"}, "dana", "", "found out late")).
					To(Equal([]string{"violated:V-28"}))
				b := folded(l).Board()
				Expect(conflictsOf(b, "V-28")).To(Equal([]string{"V-27"}))
				Expect(b.Status("V-27")).To(Equal(task.StatusInProgress))
				Expect(b.Status("V-28")).To(Equal(task.StatusInProgress), "nothing is taken from anybody")
				Expect(b.State("V-27").Forced).To(BeTrue())
			})

			// The two facts are different, as an edge's are: what was waived is
			// that the pair already overlapped, not that it may again.
			It("does not waive the conflict for the next start of either", func() {
				l, _ := seeded(repo, withCriteria("V-27", "c"), withCriteria("V-28", "c"),
					act("V-27", task.Started), act("V-28", task.Started))
				Expect(task.Conflict(l, folded(l), "V-27", []string{"V-28"}, "dana", "", "found out late")).
					Error().NotTo(HaveOccurred())
				Expect(task.Stop(l, folded(l), "V-27", "dana", "one at a time")).To(Succeed())
				Expect(gateStart(l, folded(l), "V-27", "dana")).To(MatchError(ContainSubstring("(conflict:V-28)")))
			})

			DescribeTable("is not refused where only one is",
				func(events ...task.Event) {
					l, _ := seeded(repo, append([]task.Event{withCriteria("V-27", "c"), withCriteria("V-28", "c")}, events...)...)
					Expect(declare(l, "V-27", "V-28")).To(Succeed())
				},
				Entry("the task it is declared on", act("V-27", task.Started)),
				Entry("the other", act("V-28", task.Started)),
				Entry("the other's work having merged",
					act("V-27", task.Started), act("V-28", task.Started), act("V-28", task.Shipped)),
				Entry("the other accepted",
					act("V-27", task.Started), act("V-28", task.Started), act("V-28", task.Closed)),
			)
		})
	})

	// The verbs refuse both before they build an event, and Validate is asked by
	// callers that build their own.
	DescribeTable("naming no other task is refused by the board",
		func(kind task.EventKind, want string) {
			b := task.Fold(pair())
			Expect(b.Validate([]task.Event{{Task: "V-27", Kind: kind, Actor: "specs"}})).To(MatchError(ContainSubstring(want)))
		},
		Entry("declaring one", task.Conflicted, "names no task to conflict with"),
		Entry("dropping one", task.Unconflicted, "names no conflict to drop"),
	)

	Describe("two in progress together", func() {
		both := func(ids ...string) task.Board {
			events := pair(withCriteria("V-30", "c"))
			for _, id := range ids {
				events = append(events, act(id, task.Started))
			}
			return task.Fold(events)
		}

		It("are said to be on each of the two, on the board and in the document", func() {
			b := both("V-27", "V-28", "V-30")
			for id, other := range map[string]string{"V-27": "V-28", "V-28": "V-27"} {
				Expect(b.Beside(id)).To(Equal([]string{other}))
				Expect(task.NewTask(b, id).InProgressBeside).To(Equal([]string{other}))
			}
			out := rendered(b, task.RenderOpts{Output: task.OutputText, Detail: true})
			Expect(out).To(MatchRegexp(`(?m)V-27 .*in_progress.*in progress beside V-28$`))
			Expect(out).To(MatchRegexp(`(?m)V-28 .*in_progress.*in progress beside V-27$`))
			Expect(strings.Count(out, "in progress beside")).To(Equal(2), "V-30 conflicts with neither")
		})

		It("are not, where one of them is only held", func() {
			b := both("V-27")
			for _, id := range []string{"V-27", "V-28"} {
				Expect(b.Beside(id)).To(BeEmpty())
				Expect(task.NewTask(b, id).InProgressBeside).To(BeEmpty())
			}
		})
	})

	Describe("dropping one", func() {
		It("works from either end, and on a removed task", func() {
			for _, ends := range [][2]string{{"V-27", "V-28"}, {"V-28", "V-27"}} {
				l, d := seeded(logRepo(), pair(removed("V-28", "a duplicate"))...)
				Expect(task.Define(l, d, task.UnconflictEvent(ends[0], []string{ends[1]}, "dana", ""))).To(Succeed())
				Expect(conflictsOf(folded(l).Board(), "V-27")).To(BeEmpty())
			}
		})

		It("refuses one the two do not have, naming the ones the task does", func() {
			l, d := seeded(logRepo(), pair(withCriteria("V-30", "c"))...)
			err := task.Define(l, d, task.UnconflictEvent("V-27", []string{"V-30"}, "dana", ""))
			Expect(err).To(MatchError(task.ErrRejected))
			Expect(err).To(MatchError(ContainSubstring("it conflicts with V-28")))
		})
	})

	Describe("a retraction", func() {
		It("says which conflicting tasks it leaves in progress beside this one", func() {
			l, d := seeded(logRepo(), pair(act("V-27", task.Started), act("V-27", task.Closed),
				task.Event{Task: "V-28", Kind: task.Started, Actor: "sam"})...)
			r, err := task.Retract(l, d, "V-27", "dana", "the numbers were wrong")
			Expect(err).NotTo(HaveOccurred())
			Expect(r.Beside).To(Equal([]task.Dependent{{Task: "V-28", Status: task.StatusInProgress, Claimant: "sam"}}))
			Expect(folded(l).Board().Status("V-28")).To(Equal(task.StatusInProgress), "nothing is taken from anybody")
		})

		It("says nothing of them where the work had merged, since that is where it goes back to", func() {
			l, d := seeded(logRepo(), pair(act("V-27", task.Started), act("V-27", task.Shipped), act("V-27", task.Closed),
				act("V-28", task.Started))...)
			r, err := task.Retract(l, d, "V-27", "dana", "the numbers were wrong")
			Expect(err).NotTo(HaveOccurred())
			Expect(r.Beside).To(BeEmpty())
		})
	})

	Describe("a file of tasks", func() {
		one := func(id string, with ...string) task.Def {
			return task.Def{
				ID: id, Title: id, Conflicts: with,
				Criteria: []task.Criterion{{Name: "c", Text: "what finishing it means"}},
			}
		}

		It("writes a conflict ahead of the task that states it, and either may be listed first", func() {
			events := task.AddEvents([]task.Def{one("V-27", "V-28"), one("V-28")}, "dana", "the plan")
			kinds := make([]task.EventKind, 0, len(events))
			for _, e := range events {
				kinds = append(kinds, e.Kind)
				Expect(e.Reason).To(Equal("the plan"))
			}
			Expect(kinds).To(Equal([]task.EventKind{task.Conflicted, task.Added, task.Added}))
			Expect(task.Fold(nil).Validate(events)).To(Succeed())
		})

		It("is refused with the event of the task that states a conflict nothing defines", func() {
			events := task.AddEvents([]task.Def{one("V-27", "V-28"), one("V-28", "BC-99"), one("V-30")}, "dana", "")
			err := task.Fold(nil).Validate(events)
			Expect(err).To(MatchError(ContainSubstring("BC-99, which no definition declares")))
			rejection, found := errors.AsType[*task.Rejection](err)
			Expect(found).To(BeTrue())
			Expect(events[rejection.At].Task).To(Equal("V-28"))
		})

		It("is refused as a duplicate where the board has the id already, whatever it says of conflicts", func() {
			events := task.AddEvents([]task.Def{one("V-30"), one("V-27", "V-28"), one("V-28")}, "dana", "")
			for _, board := range [][]task.Event{
				{withCriteria("V-27", "c")},
				{withCriteria("V-27", "c"), withCriteria("V-28", "c"), conflicted("V-27", "V-28")},
			} {
				err := task.Fold(board).Validate(events)
				Expect(err).To(MatchError(ContainSubstring("the board already holds V-27, so adding V-27")))
				rejection, found := errors.AsType[*task.Rejection](err)
				Expect(found).To(BeTrue())
				Expect(events[rejection.At]).To(And(HaveField("Kind", task.Added), HaveField("Task", "V-27")))
			}
		})

		It("writes one stated on both tasks once", func() {
			events := task.AddEvents([]task.Def{one("V-27", "V-28"), one("V-28", "v-27", "V-30"), one("V-30", "V-28")}, "dana", "")
			Expect(task.Fold(nil).Validate(events)).To(Succeed())
			b := task.Fold(events)
			Expect(conflictsOf(b, "V-27")).To(Equal([]string{"V-28"}))
			Expect(conflictsOf(b, "V-28")).To(Equal([]string{"V-27", "V-30"}))
			Expect(events).To(HaveLen(5), "three tasks, and one event for each of the two that state a new conflict")
		})

		It("leaves one a task states twice itself for the board to refuse", func() {
			err := task.Fold(nil).Validate(task.AddEvents([]task.Def{one("V-28"), one("V-27", "V-28", "V-28")}, "dana", ""))
			Expect(err).To(MatchError(ContainSubstring("already conflicts with")))
		})
	})

	Describe("the documents", func() {
		spec := func(b task.Board, id string) string {
			GinkgoHelper()
			var out bytes.Buffer
			Expect(task.WriteSpec(&out, b, id)).To(Succeed())
			return out.String()
		}

		It("show the conflict and the other's state, and what holds the task", func() {
			b := task.Fold(pair(act("V-27", task.Started)))
			t := task.NewTask(b, "V-28")
			Expect(t.State).To(Equal(task.StatusBlocked))
			Expect(t.Conflicts).To(Equal([]task.Dependency{{ID: "V-27", State: task.StatusInProgress}}))
			Expect(t.BlockedByConflict).To(Equal([]string{"V-27"}))
			Expect(t.BlockedOn).To(BeEmpty())
		})

		It("state it in the settable subset of both, and leave a removed task out", func() {
			b := task.Fold(pair())
			Expect(spec(b, "V-27")).To(ContainSubstring("conflicts:\n  - V-28\n"))
			Expect(spec(b, "V-28")).To(ContainSubstring("conflicts:\n  - V-27\n"))

			gone := task.Fold(pair(removed("V-28", "a duplicate")))
			Expect(spec(gone, "V-27")).NotTo(ContainSubstring("conflicts"), "add would refuse the document that named it")
			Expect(conflictsOf(gone, "V-27")).To(Equal([]string{"V-28"}), "a reading does not write to the board")
		})

		// What was removed may be added again, on this board's successor or on
		// another, and a conflict dropped from its document would be lost there
		// with nothing saying so.
		It("state every one a removed task had in its own", func() {
			b := task.Fold(pair(withCriteria("V-30", "c"), conflicted("V-30", "V-28"),
				removed("V-28", "a duplicate"), removed("V-30", "a duplicate")))
			Expect(spec(b, "V-28")).To(ContainSubstring("conflicts:\n  - V-27\n  - V-30\n"))
			Expect(spec(b, "V-27")).NotTo(ContainSubstring("conflicts"))
		})

		It("are what they were for a task with none", func() {
			b := task.Fold([]task.Event{withCriteria("V-27", "c")})
			Expect(spec(b, "V-27")).NotTo(ContainSubstring("conflict"))
			var out bytes.Buffer
			Expect(task.Describe(&out, b, "V-27")).To(Succeed())
			Expect(out.String()).NotTo(ContainSubstring("conflict"))
		})
	})

	Describe("the history", func() {
		It("is part of both tasks' accounts, and names the one it was typed on", func() {
			events := pair(withCriteria("V-30", "c"), unconflicted("V-28", "V-27"))
			Expect(chronicled(events, "V-27")).To(MatchRegexp(`conflicted .*with V-28`))
			Expect(chronicled(events, "V-27")).To(MatchRegexp(`unconflicted .*V-28  with V-27`))
			Expect(chronicled(events, "V-28")).To(MatchRegexp(`conflicted .*V-27  with V-28`))
			Expect(chronicled(events, "V-30")).NotTo(ContainSubstring("conflicted"))
			Expect(documented(events, "V-28")).To(ContainSubstring("conflicts:\n      - V-28\n"))
		})
	})

	Describe("the graph", func() {
		events := func() []task.Event {
			return []task.Event{withCriteria("V-3", "c"), depending("V-27", "V-3"), depending("V-28", "V-3"), conflicted("V-28", "V-27")}
		}

		It("draws it once, apart from the dependencies, in Mermaid", func() {
			Expect(drawn(task.Fold(events()), task.GraphMermaid)).To(Equal(strings.Join([]string{
				"flowchart TD",
				"  %% pitmaster: 3 tasks, 2 dependencies, 1 conflict",
				"  %% an arrow points from a task to what it waits on",
				"  %% a broken line with no arrow joins two tasks that may not be in progress together",
				`  n0["V-27: blocked"]`,
				`  n1["V-28: blocked"]`,
				`  n2["V-3: ready"]`,
				"  n0 --> n2",
				"  n1 --> n2",
				"  n0 -.- n1",
				"",
			}, "\n")))
		})

		It("draws it once, apart from the dependencies, in DOT", func() {
			got := drawn(task.Fold(events()), task.GraphDOT)
			Expect(got).To(ContainSubstring("  n1 -> n2;\n  n0 -> n1 [dir=none, style=dashed, constraint=false];\n}\n"))
			Expect(strings.Count(got, "dashed")).To(Equal(1))
		})

		It("draws none with a removed task, which is no node", func() {
			got := drawn(task.Fold(append(events(), removed("V-28", "a duplicate"))), task.GraphMermaid)
			Expect(got).NotTo(ContainSubstring("conflict"))
			Expect(got).NotTo(ContainSubstring("-.-"))
		})
	})
})
