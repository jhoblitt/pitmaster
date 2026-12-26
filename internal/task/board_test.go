package task_test

import (
	"errors"
	"fmt"
	"slices"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

var _ = Describe("the board", func() {
	Describe("Validate", func() {
		It("refuses a second task with one id, compared case-insensitively", func() {
			b := task.Fold([]task.Event{added("T-9", "the first")})
			err := b.Validate([]task.Event{added("t-9", "the second")})
			Expect(err).To(MatchError(ContainSubstring("already holds T-9")))
			Expect(err).To(MatchError(ContainSubstring("an update is depend, conflict, criteria or tag")))
		})

		It("refuses a dependency on a task the board does not hold", func() {
			b := task.Fold([]task.Event{added("BC-9", "the real one")})
			Expect(b.Validate([]task.Event{
				task.DependEvent("BC-9", []string{"BC-99"}, "specs", ""),
			})).To(MatchError(ContainSubstring("BC-99, which no definition declares")))
		})

		It("refuses an edge that closes a cycle, naming the loop", func() {
			b := task.Fold([]task.Event{
				added("BC-26", "one"), added("BC-27", "the other"),
				task.DependEvent("BC-26", []string{"BC-27"}, "specs", ""),
			})
			Expect(b.Validate([]task.Event{
				task.DependEvent("BC-27", []string{"BC-26"}, "specs", ""),
			})).To(MatchError(ContainSubstring("BC-27 -> BC-26 -> BC-27")))
		})

		It("refuses removing a dependency the task does not hold", func() {
			b := task.Fold([]task.Event{added("T-9", "a task"), added("V33", "another")})
			Expect(b.Validate([]task.Event{
				task.UndependEvent("T-9", []string{"V33"}, "specs", ""),
			})).To(MatchError(ContainSubstring("does not depend on V33")))
		})

		It("refuses removing a tag the task does not carry", func() {
			b := task.Fold([]task.Event{added("T-9", "a task")})
			Expect(b.Validate([]task.Event{
				task.UntagEvent("T-9", []string{"unit"}, "specs", ""),
			})).To(MatchError(ContainSubstring(`carries no tag "unit"`)))
		})

		// Every kind that acts on a definition is here, which is the whole of
		// what reaches the sentence below.
		//
		// IT NAMES THE VERB SOMEBODY TYPED, never the event's kind. A kind is
		// past tense because it records what happened, so interpolating it where
		// the verb belonged printed "so there is nothing to closed", "so there
		// is nothing to recorded" and "so there is nothing to criteria_set" --
		// right about the refusal and the exit code, wrong in the sentence
		// (owner, 2026-12-21; event.go, verbs).
		DescribeTable("refuses any change to a task the board does not hold, naming the verb",
			func(e task.Event, verb string) {
				err := task.Fold(nil).Validate([]task.Event{e})
				Expect(err).To(MatchError(task.ErrRejected))
				Expect(err).To(MatchError(ContainSubstring(
					"the board holds no task T-9, so there is nothing for " + verb + " to act on")))
				Expect(err).NotTo(MatchError(ContainSubstring(string(e.Kind))),
					"the event's kind is in the sentence where the verb belongs")
			},
			Entry("depend", task.DependEvent("T-9", []string{"V33"}, "specs", ""), "depend"),
			Entry("undepend", task.UndependEvent("T-9", []string{"V33"}, "specs", ""), "undepend"),
			Entry("criteria",
				task.CriteriaEvent("T-9", []task.Criterion{{Name: "c", Text: "t"}}, "specs", ""), "criteria"),
			Entry("tag", task.TagEvent("T-9", map[string]string{"unit": "T"}, "specs", ""), "tag"),
			Entry("untag", task.UntagEvent("T-9", []string{"unit"}, "specs", ""), "untag"),
			Entry("record", act("T-9", task.Recorded), "record"),
			Entry("close", act("T-9", task.Closed), "close"),
			Entry("remove", removed("T-9", "r"), "remove"),
			Entry("restore", restored("T-9"), "restore"),
		)

		Describe("a removed task", func() {
			var b task.Board

			BeforeEach(func() {
				b = task.Fold([]task.Event{
					tagged("V22", "removed", map[string]string{"unit": "V"}),
					withCriteria("V23", "c"),
					task.DependEvent("V22", []string{"V23"}, "specs", ""),
					removed("V22", "nobody will do it"),
				})
			})

			// The id is typed in the other case, so each refusal has to name the
			// task by the spelling the board holds.
			DescribeTable("takes no edge onto it, and its id is not free",
				func(e task.Event, named string) {
					err := b.Validate([]task.Event{e})
					Expect(err).To(MatchError(task.ErrRejected))
					Expect(err).To(MatchError(ContainSubstring(named)))
					Expect(err).To(MatchError(ContainSubstring("restore is what puts it back on the board")))
				},
				Entry("an edge from a task that exists",
					task.DependEvent("V23", []string{"v22"}, "specs", ""), "V22, which was removed"),
				Entry("an edge from a task being added",
					task.AddEvent(task.Def{ID: "T-9", Title: "t", Dependencies: []string{"v22"}}, "specs", ""),
					"V22, which was removed"),
				Entry("a second task under its id", added("v22", "again"), "already holds V22, which was removed"),
			)

			DescribeTable("still takes every change to what it is",
				func(e task.Event) {
					Expect(b.Validate([]task.Event{e})).To(Succeed())
				},
				Entry("tag", task.TagEvent("V22", map[string]string{"area": "docs"}, "specs", "")),
				Entry("untag", task.UntagEvent("V22", []string{"unit"}, "specs", "")),
				Entry("criteria", task.CriteriaEvent("V22", []task.Criterion{{Name: "d", Text: "t"}}, "specs", "")),
				Entry("undepend", task.UndependEvent("V22", []string{"V23"}, "specs", "")),
			)

			It("is judged within a batch as the events before it would leave it", func() {
				edge := task.DependEvent("V23", []string{"V22"}, "specs", "")
				undone := task.UndependEvent("V22", []string{"V23"}, "specs", "")
				Expect(b.Validate([]task.Event{undone, restored("V22"), edge})).To(Succeed())
				Expect(b.Validate([]task.Event{undone, restored("V22"), removed("V22", "r"), edge})).
					To(MatchError(ContainSubstring("which was removed")))
			})
		})

		It("refuses changing the criteria an acceptance was pinned to", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "gc-column"), act("T-9", task.Started), act("T-9", task.Closed),
			})
			Expect(b.Validate([]task.Event{
				task.CriteriaEvent("T-9", []task.Criterion{{Name: "other", Text: "t"}}, "specs", ""),
			})).To(MatchError(ContainSubstring("withdraw the judgment")))
		})

		Describe("a batch of new tasks", func() {
			It("may depend on itself, whichever of the two comes first", func() {
				b := task.Fold(nil)
				Expect(b.Validate([]task.Event{depending("S1"), depending("S2", "S1")})).To(Succeed())
				Expect(b.Validate([]task.Event{depending("S2", "S1"), depending("S1")})).To(Succeed())
			})

			It("is refused as the cycle it is where it closes one, naming the loop", func() {
				err := task.Fold([]task.Event{depending("S0")}).Validate([]task.Event{
					depending("S1", "S3", "S0"), depending("S2", "S1"), depending("S3", "S2"),
				})
				Expect(err).To(MatchError(task.ErrRejected))
				Expect(err).To(MatchError(ContainSubstring("cycle: S1 -> S3 -> S2 -> S1")))
				Expect(err).NotTo(MatchError(ContainSubstring("no definition declares")))
			})

			It("is refused where a dependency is in neither the batch nor the board, saying which event", func() {
				err := task.Fold(nil).Validate([]task.Event{
					depending("S1", "S3"), depending("S2", "BC-99"), depending("S3"),
				})
				Expect(err).To(MatchError(task.ErrRejected))
				Expect(err).To(MatchError(ContainSubstring("S2 would depend on BC-99, which no definition declares")))
				rejection, found := errors.AsType[*task.Rejection](err)
				Expect(found).To(BeTrue())
				Expect(rejection.At).To(Equal(1))
			})

			It("is refused where a dependency was removed, listed before it or not", func() {
				b := task.Fold([]task.Event{depending("S0"), removed("S0", "not wanted")})
				Expect(b.Validate([]task.Event{depending("S1", "S0")})).To(MatchError(ContainSubstring("S0, which was removed")))
			})

			// A batch lands under one move of the branch, so a reader has all of it
			// or none. This is what a log cut short by hand reads as: a task whose
			// prerequisite is missing is held, never released.
			It("holds more tasks the less of it is read, and never fewer", func() {
				stated := func(id string, conflicts []string, on ...string) task.Def {
					return task.Def{ID: id, Title: id, Dependencies: on, Conflicts: conflicts, Criteria: []task.Criterion{{Name: "c", Text: "t"}}}
				}
				// Each conflict a different way: with a task listed later, with one
				// listed earlier, on both, and with one the board has already.
				board := []task.Event{withCriteria("B1", "c")}
				events := task.AddEvents([]task.Def{
					stated("S3", nil, "S1", "S2"), stated("S2", nil, "S1"), stated("S4", []string{"S5"}), stated("S1", nil),
					stated("S5", nil), stated("S6", []string{"S7", "S4"}), stated("S7", []string{"S6", "B1"}),
				}, "specs", "")
				Expect(task.Fold(board).Validate(events)).To(Succeed())

				// What can be started, and what can be beside each task once it is.
				startable := func(b []task.Event, after ...task.Event) []string {
					folded := task.Fold(slices.Concat(b, after))
					return slices.DeleteFunc(folded.IDs(), func(id string) bool { return len(task.StartRefusals(folded, id)) > 0 })
				}
				whole := slices.Concat(board, events)
				Expect(startable(whole)).To(ConsistOf("B1", "S1", "S4", "S5", "S6", "S7"))
				for n := range events {
					part := slices.Concat(board, events[:n])
					can := startable(part)
					Expect(startable(whole)).To(ContainElements(can), "%d events in", n)
					for _, first := range can {
						Expect(startable(whole, act(first, task.Started))).
							To(ContainElements(startable(part, act(first, task.Started))), "%d events in, after %s", n, first)
					}
				}
			})
		})

		It("refuses evidence naming a criterion the task does not declare", func() {
			b := task.Fold([]task.Event{withCriteria("T-9", "gc-column")})
			Expect(b.Validate([]task.Event{{
				Task: "T-9", Kind: task.Recorded, Actor: "specs",
				Results: []task.Result{{Criterion: "scripts", Data: map[string]any{"exit": 0}}},
			}})).To(MatchError(ContainSubstring("does not declare")))
		})

		It("says nothing about where a task stands, which is the gates' question", func() {
			b := task.Fold([]task.Event{added("T-9", "no criteria at all")})
			Expect(b.Validate([]task.Event{act("T-9", task.Started)})).To(Succeed())
			Expect(task.StartRefusals(b, "T-9")).NotTo(BeEmpty())
		})
	})

	Describe("Unresolved", func() {
		It("holds a task behind a dependency that is not done, and releases it when it is", func() {
			open := task.Fold([]task.Event{
				withCriteria("V33", "c"), withCriteria("T-9", "c"),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
				act("V33", task.Started), act("V33", task.Shipped),
			})
			Expect(open.Unresolved("T-9")).To(Equal([]string{"V33"}),
				"merged is not accepted, and only accepted releases a dependency")
			Expect(open.Status("T-9")).To(Equal(task.StatusBlocked))

			accepted := task.Fold([]task.Event{
				withCriteria("V33", "c"), withCriteria("T-9", "c"),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
				act("V33", task.Started), act("V33", task.Closed),
			})
			Expect(accepted.Unresolved("T-9")).To(BeEmpty())
			Expect(accepted.Status("T-9")).To(Equal(task.StatusReady))
		})

		It("holds a task behind a dependency nothing declares, whatever the log says of that id", func() {
			b := task.Fold([]task.Event{
				task.AddEvent(task.Def{
					ID: "T-9", Title: "a dangling edge", Dependencies: []string{"BC-99"},
					Criteria: []task.Criterion{{Name: "c", Text: "t"}},
				}, "specs", ""),
				// An event about BC-99 that no definition ever added.
				act("BC-99", task.Closed),
			})
			Expect(b.Declares("BC-99")).To(BeFalse())
			Expect(b.Unresolved("T-9")).To(Equal([]string{"BC-99"}))
			Expect(b.Status("T-9")).To(Equal(task.StatusBlocked), "the fail-safe direction holds the task")
		})
	})

	Describe("a log that declares a cycle", func() {
		// Every write refuses a cycle, and a write-time check protects no
		// reader: the log is a branch, so a hand-made commit carrying one
		// reaches the fold anyway, and a foreign commit's events are rendered
		// rather than dropped. The fold has to survive it.
		cyclic := func() task.Board {
			return task.Fold([]task.Event{
				withCriteria("BC-26", "c"),
				withCriteria("BC-27", "c"),
				task.DependEvent("BC-26", []string{"BC-27"}, "a hand", ""),
				task.DependEvent("BC-27", []string{"BC-26"}, "a hand", ""),
			})
		}

		It("folds without running the stack out, and holds every task in the loop", func() {
			b := cyclic()
			Expect(b.Status("BC-26")).To(Equal(task.StatusBlocked))
			Expect(b.Status("BC-27")).To(Equal(task.StatusBlocked))
			Expect(b.Unresolved("BC-26")).To(Equal([]string{"BC-27"}))
			Expect(b.Unresolved("BC-27")).To(Equal([]string{"BC-26"}))
		})

		It("reports the loop, rather than leaving a board blocked with nothing saying why", func() {
			b := cyclic()
			Expect(b.Cycles()).To(Equal([]string{"BC-26", "BC-27"}))
			Expect(b.Loop("BC-26")).To(Equal([]string{"BC-26", "BC-27", "BC-26"}))
		})

		// The removed two hold each other as well, and BC-26 names them first:
		// a walk that went through them would report their loop as BC-26's.
		It("names no removed task in the loop", func() {
			b := task.Fold([]task.Event{
				withCriteria("BC-1", "c"), withCriteria("BC-2", "c"),
				task.DependEvent("BC-1", []string{"BC-2"}, "a hand", ""),
				task.DependEvent("BC-2", []string{"BC-1"}, "a hand", ""),
				removed("BC-1", "r"), removed("BC-2", "r"),
				withCriteria("BC-26", "c"), withCriteria("BC-27", "c"),
				task.DependEvent("BC-26", []string{"BC-1", "BC-27"}, "a hand", ""),
				task.DependEvent("BC-27", []string{"BC-26"}, "a hand", ""),
			})
			Expect(b.Cycles()).To(Equal([]string{"BC-26", "BC-27"}))
			Expect(b.Loop("BC-26")).To(Equal([]string{"BC-26", "BC-27", "BC-26"}))
		})

		It("refuses to start either of them, the refusal naming what it waits on", func() {
			Expect(refusalNames(task.StartRefusals(cyclic(), "BC-26"))).
				To(Equal([]string{"blocked:BC-27"}))
		})

		It("folds a deep chain in reasonable time, deciding each status once", func() {
			const depth = 2000
			events := make([]task.Event, 0, 2*depth)
			for i := range depth {
				events = append(events, withCriteria(fmt.Sprintf("S%d", i), "c"))
				if i > 0 {
					events = append(events, task.DependEvent(
						fmt.Sprintf("S%d", i), []string{fmt.Sprintf("S%d", i-1)}, "specs", ""))
				}
			}
			start := time.Now()
			b := task.Fold(events)
			Expect(time.Since(start)).To(BeNumerically("<", 10*time.Second))
			Expect(b.Status(fmt.Sprintf("S%d", depth-1))).To(Equal(task.StatusBlocked),
				"S0 carries criteria and nothing holds it, but nothing has accepted it either")
			Expect(b.Status("S0")).To(Equal(task.StatusReady))
		})
	})

	Describe("the tasks taken off it", func() {
		It("are every task the log holds, parted into what is on the board and what is not", func() {
			b := task.Fold([]task.Event{
				added("T-9", "stays"), added("V22", "goes"), added("V23", "goes and comes back"),
				removed("V22", "r"), removed("V23", "r"), restored("V23"), act("GHOST", task.Started),
			})
			Expect(b.IDs()).To(Equal([]string{"GHOST", "T-9", "V22", "V23"}))
			Expect(b.OnBoard()).To(Equal([]string{"GHOST", "T-9", "V23"}))
			Expect(b.Removed()).To(Equal([]string{"V22"}))
		})
	})

	Describe("Dependents", func() {
		It("names every task that waits on one, once each and in order", func() {
			b := task.Fold([]task.Event{
				added("V33", "the prerequisite"), added("T-9", "one"), added("T-10", "another"),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
				task.DependEvent("T-10", []string{"V33"}, "specs", ""),
			})
			Expect(b.Dependents("V33")).To(Equal([]string{"T-10", "T-9"}))
			Expect(b.Dependents("T-9")).To(BeEmpty())
		})
	})

	Describe("what it hands back", func() {
		It("lends no slice or map a caller could write through", func() {
			b := task.Fold([]task.Event{
				task.AddEvent(task.Def{
					ID: "T-9", Title: "t", Tags: map[string]string{"unit": "T"},
					Criteria: []task.Criterion{{Name: "c", Text: "t"}},
				}, "specs", ""),
				added("V33", "the prerequisite"),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
			})

			def, _ := b.Def("T-9")
			def.Tags["unit"] = "edited"
			def.Dependencies[0] = "edited"

			again, _ := b.Def("T-9")
			Expect(again.Tags).To(Equal(map[string]string{"unit": "T"}))
			Expect(again.Dependencies).To(Equal([]string{"V33"}))
		})
	})
})
