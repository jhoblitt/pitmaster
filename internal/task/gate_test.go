package task_test

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// refusalNames is what a force would have to quote, which is the whole of what
// a gate's answer is compared by.
func refusalNames(refusals []task.Refusal) []string {
	out := make([]string, 0, len(refusals))
	for _, r := range refusals {
		out = append(out, r.Name())
	}
	return out
}

// treeOf is a tree the repository actually holds: the fixture's own commit on
// main. A result's tree is verified to resolve, so a spec naming an invented
// one would be a spec about a repository nobody has.
func treeOf(repo string) string { return plumb(repo, "", "rev-parse", "main^{tree}") }

// emptyTreeOf is a second tree the repository holds, written for the specs
// that need two answers to name different ones.
func emptyTreeOf(repo string) string { return plumb(repo, "", "mktree") }

// absentTree is a well-formed object id no repository holds. The zero id
// resolves to nothing in any repository, which is the one id that can be
// written down as absent rather than made absent.
const absentTree = "0000000000000000000000000000000000000000"

// seeded is a log holding the events given, and the board they fold to.
func seeded(repo string, events ...task.Event) (*task.Log, task.Folded) {
	l := openLog(repo, task.BranchRef(task.DefaultBranch))
	if len(events) > 0 {
		Expect(l.AppendAt(l.Tip(), events...)).To(Succeed())
	}
	d, err := task.FoldLog(l)
	Expect(err).NotTo(HaveOccurred())
	return l, d
}

// acceptedWith is a task's life up to an acceptance, with its one criterion
// answered.
func acceptedWith(id, criterion string) []task.Event {
	return []task.Event{
		withCriteria(id, criterion),
		act(id, task.Started),
		{Task: id, Kind: task.Recorded, Actor: "specs", Results: []task.Result{
			{Criterion: criterion, Data: map[string]any{"exit": 0}},
		}},
		act(id, task.Closed),
	}
}

// gateStart, gateRecord and gateClose run a gate verb with no override and
// answer with the error alone. Most specs here are about what a gate refuses
// rather than about what a force waived, and the verbs answer with both because
// the layer above them reports which refusals it overrode (gate.go, Start).
func gateStart(l *task.Log, d task.Folded, id, actor string) error {
	_, err := task.Start(l, d, id, actor, "")
	return err
}

func gateRecord(l *task.Log, d task.Folded, id, actor string, results []task.Result) error {
	_, err := task.Record(l, d, id, actor, results, "")
	return err
}

func gateClose(l *task.Log, d task.Folded, id, actor string, results []task.Result) error {
	_, err := task.Close(l, d, id, actor, results, "")
	return err
}

var _ = Describe("the gates", func() {
	var repo string

	BeforeEach(func() { repo = logRepo() })

	Describe("the start gate", func() {
		It("names every reason it refuses, with the name a force quotes", func() {
			b := task.Fold([]task.Event{
				added("T-9", "no criteria"),
				added("V33", "a prerequisite"),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
				act("T-9", task.Started),
			})
			Expect(refusalNames(task.StartRefusals(b, "T-9"))).To(Equal([]string{
				"incomplete", "blocked:V33", "claimed:specs",
			}))
		})

		It("refuses a task the board does not hold", func() {
			Expect(refusalNames(task.StartRefusals(task.Fold(nil), "T-9"))).
				To(ContainElement("unadded"))
		})

		It("names a dangling dependency as undeclared rather than blocked", func() {
			b := task.Fold([]task.Event{
				task.AddEvent(task.Def{
					ID: "T-9", Title: "t", Dependencies: []string{"BC-99"},
					Criteria: []task.Criterion{{Name: "c", Text: "t"}},
				}, "specs", ""),
			})
			Expect(refusalNames(task.StartRefusals(b, "T-9"))).To(Equal([]string{"undeclared:BC-99"}))
		})

		It("lets a start through and records the criteria it was made against", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"))
			Expect(gateStart(l, d, "T-9", "an implementer")).To(Succeed())

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(after.Board().Status("T-9")).To(Equal(task.StatusInProgress))
			Expect(after.Board().State("T-9").Claimant).To(Equal("an implementer"))

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			def, _ := after.Board().Def("T-9")
			Expect(events[len(events)-1].CriteriaPin).To(Equal(task.CriteriaPin("T-9", def.Criteria)))
		})

		It("refuses a start the gate holds, and writes nothing", func() {
			l, d := seeded(repo, added("T-9", "no criteria"))
			err := gateStart(l, d, "T-9", "an implementer")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("incomplete")))

			events, readErr := l.Read()
			Expect(readErr).NotTo(HaveOccurred())
			Expect(events).To(HaveLen(1), "the refusal appended something")
		})

		It("finds a merged task startable, which is how somebody else's work is accepted", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"), act("T-9", task.Shipped))
			Expect(gateStart(l, d, "T-9", "the controller")).To(Succeed())
		})
	})

	Describe("the acceptance gate", func() {
		It("refuses a criterion nothing answers, by name", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "gc-column", "scripts"), act("T-9", task.Started),
			})
			Expect(refusalNames(task.CloseRefusals(b, "T-9", nil))).To(Equal([]string{
				"uncovered:gc-column", "uncovered:scripts",
			}))
		})

		It("counts the results of the act in hand as answers", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "gc-column", "scripts"), act("T-9", task.Started),
			})
			recording := []task.Result{{Criterion: "gc-column", Data: map[string]any{"exit": 0}}}
			Expect(refusalNames(task.CloseRefusals(b, "T-9", recording))).
				To(Equal([]string{"uncovered:scripts"}))
		})

		It("counts a result already recorded as an answer", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "gc-column"), act("T-9", task.Started),
				{Task: "T-9", Kind: task.Recorded, Actor: "specs", Results: []task.Result{
					{Criterion: "gc-column", Data: map[string]any{"exit": 0}},
				}},
			})
			Expect(task.CloseRefusals(b, "T-9", nil)).To(BeEmpty())
		})

		It("refuses a close on a task nobody is working on", func() {
			b := task.Fold([]task.Event{withCriteria("T-9", "c")})
			Expect(refusalNames(task.CloseRefusals(b, "T-9", nil))).To(ContainElement("unclaimed"))
		})

		It("accepts, pinning the criteria the judgment was made against", func() {
			tree := treeOf(repo)
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			Expect(gateClose(l, d, "T-9", "the controller", []task.Result{
				{Criterion: "gc-column", Tree: tree, Data: map[string]any{"exit": 0}},
			})).To(Succeed())

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(after.Board().Status("T-9")).To(Equal(task.StatusDone))
			def, _ := after.Board().Def("T-9")
			Expect(after.Board().State("T-9").CriteriaPin).To(Equal(task.CriteriaPin("T-9", def.Criteria)))

			answer, answered := after.Board().Answer("T-9", "gc-column")
			Expect(answered).To(BeTrue())
			Expect(answer.Tree).To(Equal(tree), "the tree is kept verbatim")
		})

		It("does not judge an answer: a failing result is as acceptable as a passing one", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			Expect(gateClose(l, d, "T-9", "the controller", []task.Result{
				{Criterion: "gc-column", Data: map[string]any{"exit": 1}},
			})).To(Succeed())
		})

		It("refuses evidence that names a criterion the task does not declare", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			Expect(gateClose(l, d, "T-9", "the controller", []task.Result{
				{Criterion: "scripts", Data: map[string]any{"exit": 0}},
			})).To(MatchError(ContainSubstring("does not declare")))
		})
	})

	Describe("recording an answer at a time", func() {
		It("leaves the task in progress and keeps the latest answer", func() {
			monday, wednesday := treeOf(repo), emptyTreeOf(repo)
			l, d := seeded(repo, withCriteria("T-9", "gc-column", "scripts"), act("T-9", task.Started))
			Expect(gateRecord(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Tree: monday, Data: map[string]any{"exit": 1}},
			})).To(Succeed())

			mid, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(mid.Board().Status("T-9")).To(Equal(task.StatusInProgress))

			Expect(gateRecord(l, mid, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Tree: wednesday, Data: map[string]any{"exit": 0}},
			})).To(Succeed())

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			answer, _ := after.Board().Answer("T-9", "gc-column")
			Expect(answer.Tree).To(Equal(wednesday))
			Expect(refusalNames(task.CloseRefusals(after.Board(), "T-9", nil))).
				To(Equal([]string{"uncovered:scripts"}), "Monday's answer is not erased, and Wednesday's is read")
		})

		It("refuses a result with no data, which would answer a criterion and say nothing", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			Expect(gateRecord(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column"},
			})).To(MatchError(task.ErrRejected))
		})

		// The two verbs read one file and differ only in what they do when the
		// last criterion is answered, so the claim either binds both or binds
		// neither. The acceptance gate has asked for one since it was written.
		DescribeTable("refuses a task nobody is working on, as the acceptance gate does",
			func(events ...task.Event) {
				l, d := seeded(repo, events...)
				before := l.Tip()
				err := gateRecord(l, d, "T-9", "an implementer", []task.Result{
					{Criterion: "gc-column", Data: map[string]any{"exit": 0}},
				})
				Expect(err).To(MatchError(task.ErrRefused))
				Expect(err).To(MatchError(ContainSubstring("(unclaimed)")))
				Expect(l.Tip()).To(Equal(before), "a refusal writes nothing")
				Expect(refusalNames(task.RecordRefusals(d.Board(), "T-9"))).To(Equal([]string{"unclaimed"}))
			},
			Entry("one nobody has started", withCriteria("T-9", "gc-column")),
			Entry("one whose claim was given up", withCriteria("T-9", "gc-column"),
				act("T-9", task.Started), task.Event{Task: "T-9", Kind: task.Stopped, Actor: "specs", Reason: "handing it back"}),
			Entry("one that merged and is waiting to be accepted", withCriteria("T-9", "gc-column"),
				act("T-9", task.Started), act("T-9", task.Shipped)),
		)

		// Both verbs raise the one fact under one name, and each asks it:
		// waiving "record a result against work nobody holds" is not waiving
		// "accept work nobody did". One name for the question, one decision per
		// act (gate.go, carries).
		It("does not let its override accept the task as well", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"))
			waived, err := task.Record(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Data: map[string]any{"exit": 0}},
			}, "the run happened before the claim was given up")
			Expect(err).NotTo(HaveOccurred())
			Expect(waived).To(Equal([]string{"unclaimed"}))

			recorded, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(recorded.Board().State("T-9").ForcedOver).To(Equal([]string{"unclaimed"}),
				"the override is on the record either way")

			closeErr := gateClose(l, recorded, "T-9", "an implementer", nil)
			Expect(closeErr).To(MatchError(task.ErrRefused))
			Expect(closeErr).To(MatchError(ContainSubstring("(unclaimed)")))
		})

		It("lets the refusal lapse once somebody takes the task up", func() {
			b := task.Fold([]task.Event{withCriteria("T-9", "gc-column"), act("T-9", task.Started)})
			Expect(task.RecordRefusals(b, "T-9")).To(BeEmpty())
		})
	})

	// The design says a tree is verified to resolve, and this is where: at
	// every write of a result, in both verbs that write one, so that no tree
	// the log holds has ever failed to resolve (gate.go, resolving).
	Describe("a result's tree", func() {
		It("is refused by both verbs when the repository does not hold it", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			absent := []task.Result{
				{Criterion: "gc-column", Tree: absentTree, Data: map[string]any{"exit": 0}},
			}

			Expect(gateRecord(l, d, "T-9", "an implementer", absent)).
				To(MatchError(ContainSubstring("does not hold")))
			Expect(gateClose(l, d, "T-9", "the controller", absent)).
				To(MatchError(ContainSubstring("does not hold")))
		})

		// It is the call being malformed and not the board saying no: a force
		// over "the object is not here" would record an override of a fact.
		It("is the call being malformed rather than a gate refusing", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			err := gateRecord(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Tree: absentTree, Data: map[string]any{"exit": 0}},
			})
			Expect(err).To(MatchError(task.ErrRejected))
			Expect(err).NotTo(MatchError(task.ErrRefused))
		})

		It("writes nothing when it refuses, the log being where an answer is kept", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			before := l.Tip()
			Expect(gateRecord(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Tree: absentTree, Data: map[string]any{"exit": 0}},
			})).NotTo(Succeed())
			Expect(l.Tip()).To(Equal(before))
		})

		// An abbreviation git resolves today becomes ambiguous as the
		// repository grows, so a referent recorded now stops resolving later
		// with the object still there.
		It("is refused when it is an abbreviation, however resolvable", func() {
			tree := treeOf(repo)
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			Expect(gateRecord(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Tree: tree[:7], Data: map[string]any{"exit": 0}},
			})).To(MatchError(task.ErrRejected))
		})

		It("is refused when it is not an object id at all", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			for _, tree := range []string{
				"--upload-pack=whatever", "main", strings.Repeat("z", 40),
			} {
				Expect(gateRecord(l, d, "T-9", "an implementer", []task.Result{
					{Criterion: "gc-column", Tree: tree, Data: map[string]any{"exit": 0}},
				})).To(MatchError(task.ErrRejected), tree)
			}
		})

		// A commit's id is what a person has to hand after a run, and `^{tree}`
		// peels, so the question "can this repository produce the tree" is
		// answered yes. The string the log keeps is the one that was given.
		It("takes a commit's id, which peels to the tree that commit holds", func() {
			commit := plumb(repo, "", "rev-parse", "main")
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			Expect(gateRecord(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Tree: commit, Data: map[string]any{"exit": 0}},
			})).To(Succeed())

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			answer, _ := after.Board().Answer("T-9", "gc-column")
			Expect(answer.Tree).To(Equal(commit))
		})

		It("is optional: a task with no code has no tree, and forcing one would mean a lie", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			Expect(gateRecord(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Data: map[string]any{"attest": "the check was withdrawn"}},
			})).To(Succeed())
		})
	})

	// The refusal's identity is the FACT, so two gates asking one question name
	// one refusal. Before this each name began with the act, which gave one
	// fact two names and made waiving one leave the other standing.
	Describe("a refusal's name", func() {
		DescribeTable("carries the kind and its subject, and never the act that met it",
			func(r task.Refusal, want string) {
				Expect(r.Name()).To(Equal(want))
			},
			Entry("a kind about the whole task",
				task.Refusal{Kind: task.RefusalIncomplete}, "incomplete"),
			Entry("a kind naming a dependency",
				task.Refusal{Kind: task.RefusalBlocked, Subject: "T-7"}, "blocked:T-7"),
			Entry("a kind naming a criterion",
				task.Refusal{Kind: task.RefusalUncovered, Subject: "scripts"}, "uncovered:scripts"),
			Entry("the edge gate's own kind",
				task.Refusal{Kind: task.RefusalViolated, Subject: "T-7"}, "violated:T-7"),
		)

		It("is the same name at both gates for a question both gates ask", func() {
			b := task.Fold([]task.Event{
				withCriteria("V33", "c"), withCriteria("T-9", "c"),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
				act("T-9", task.Started),
			})
			Expect(refusalNames(task.StartRefusals(b, "T-9"))).To(ContainElement("blocked:V33"))
			Expect(refusalNames(task.CloseRefusals(b, "T-9", nil))).To(ContainElement("blocked:V33"))
		})
	})

	// The sentence a person reads names the gate the design names, which is now
	// the only place the act appears at all: the refusal's own name is the fact.
	// The program once called it "the close gate" in a refusal and "the
	// acceptance gate" in the brief printed beside it (cli/brief.go,
	// writeExceptions).
	Describe("the name a refusal's sentence gives the gate", func() {
		It("is the design's for both gates", func() {
			l, d := seeded(repo, withCriteria("T-9", "scripts"))
			Expect(gateStart(l, d, "T-9", "an implementer")).To(Succeed())

			started, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			closeErr := gateClose(l, started, "T-9", "an implementer", nil)
			Expect(closeErr).To(MatchError(ContainSubstring("the acceptance gate refuses T-9")))
			Expect(closeErr).To(MatchError(ContainSubstring("(uncovered:scripts)")))
			Expect(closeErr.Error()).NotTo(ContainSubstring("close gate"))

			blocked, _ := seeded(repo, withCriteria("V1", "c"), withCriteria("V2", "c"),
				task.DependEvent("V2", []string{"V1"}, "specs", ""))
			again, err := task.FoldLog(blocked)
			Expect(err).NotTo(HaveOccurred())
			Expect(gateStart(blocked, again, "V2", "an implementer")).
				To(MatchError(ContainSubstring("the start gate refuses V2")))
		})

		It("is the verb for a record, which asks the acceptance gate's question and is no gate", func() {
			l, d := seeded(repo, withCriteria("T-9", "scripts"))
			err := gateRecord(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "scripts", Data: map[string]any{"exit": 0}},
			})
			Expect(err).To(MatchError(ContainSubstring("record refuses T-9")))
			Expect(err.Error()).NotTo(ContainSubstring("gate refuses"))
		})
	})

	Describe("giving up a claim", func() {
		It("takes a reason, and refuses a task nobody holds", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"))
			Expect(task.Stop(l, d, "T-9", "specs", "")).To(MatchError(ContainSubstring("no reason")))
			Expect(task.Stop(l, d, "T-9", "specs", "the agent died")).To(MatchError(task.ErrRefused))

			started, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(gateStart(l, started, "T-9", "an implementer")).To(Succeed())
			now, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Stop(l, now, "T-9", "the controller", "the agent died")).To(Succeed())
		})
	})

	Describe("withdrawing an acceptance", func() {
		It("reports the dependents that had already started, and cascades to none of them", func() {
			l, d := seeded(repo,
				withCriteria("V33", "c"), act("V33", task.Started), act("V33", task.Closed),
				withCriteria("T-9", "c"),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
				act("T-9", task.Started),
			)
			r, err := task.Retract(l, d, "V33", "the controller", "the specs were still flaky")
			Expect(err).NotTo(HaveOccurred())
			Expect(r.Task).To(Equal("V33"))
			Expect(r.Dependents).To(Equal([]task.Dependent{
				{Task: "T-9", Status: task.StatusInProgress, Claimant: "specs"},
			}))

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(after.Board().Status("T-9")).To(Equal(task.StatusInProgress), "nothing was done to the dependent")
		})

		It("refuses a task that holds no acceptance, and names the verb that does", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"), act("T-9", task.Started))
			Expect(task.Retract(l, d, "T-9", "specs", "no")).Error().
				To(MatchError(ContainSubstring("stop verb")))
		})
	})

	Describe("accepting a task again after its acceptance was withdrawn", func() {
		// answers is one result per criterion named, each saying nothing but that
		// the run passed.
		answers := func(criteria ...string) []task.Result {
			out := make([]task.Result, 0, len(criteria))
			for _, c := range criteria {
				out = append(out, task.Result{Criterion: c, Data: map[string]any{"exit": 0}})
			}
			return out
		}
		recorded := func(criteria ...string) task.Event {
			return task.Event{Task: "T-9", Kind: task.Recorded, Actor: "specs", Results: answers(criteria...)}
		}
		// judged is a task with two criteria, both answered, and accepted on them.
		judged := func() []task.Event {
			return []task.Event{
				withCriteria("T-9", "tests", "docs"), act("T-9", task.Started),
				recorded("tests", "docs"), act("T-9", task.Closed),
			}
		}
		// back is that task with its acceptance withdrawn, and what came after.
		back := func(since ...task.Event) []task.Event {
			return append(append(judged(), withdrawn("T-9", "the run was of another branch")), since...)
		}
		reread := func(l *task.Log) task.Folded {
			GinkgoHelper()
			d, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			return d
		}

		It("refuses the answers the withdrawn acceptance was given on, naming every criterion", func() {
			l, d := seeded(repo, judged()...)
			Expect(task.Retract(l, d, "T-9", "dana", "the run was of another branch")).Error().NotTo(HaveOccurred())

			tip := l.Tip()
			err := gateClose(l, reread(l), "T-9", "specs", nil)
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(And(
				ContainSubstring(`no answer to the criterion "tests" of T-9 since the retraction: what tests asks for (uncovered:tests)`),
				ContainSubstring(`no answer to the criterion "docs" of T-9 since the retraction: what docs asks for (uncovered:docs)`))))
			Expect(l.Tip()).To(Equal(tip), "a refusal writes nothing")
		})

		DescribeTable("asks for the criteria nothing has answered since, and for no other",
			func(want []string, events []task.Event) {
				Expect(refusalNames(task.CloseRefusals(task.Fold(events), "T-9", nil))).To(Equal(want))
			},
			Entry("one answered again", []string{"uncovered:docs"}, back(recorded("tests"))),
			Entry("each answered again, one at a time", []string{}, back(recorded("docs"), recorded("tests"))),
			Entry("given up and taken over by somebody else", []string{"uncovered:tests", "uncovered:docs"},
				back(act("T-9", task.Stopped), act("T-9", task.Started))),
			Entry("answered again, accepted, and withdrawn a second time", []string{"uncovered:tests", "uncovered:docs"},
				back(recorded("tests", "docs"), act("T-9", task.Closed), withdrawn("T-9", "again"))),
			Entry("one answered after the second withdrawal", []string{"uncovered:docs"},
				back(recorded("tests", "docs"), act("T-9", task.Closed), withdrawn("T-9", "again"), recorded("tests"))),
			Entry("the list of criteria replaced, with none answered since",
				[]string{"uncovered:tests", "uncovered:docs", "uncovered:branch"},
				back(task.Event{Task: "T-9", Kind: task.CriteriaSet, Actor: "dana", Criteria: []task.Criterion{
					{Name: "tests", Text: "they pass"}, {Name: "docs", Text: "they are read"}, {Name: "branch", Text: "it is this branch"},
				}})),
			Entry("work that merged, taken up again", []string{"uncovered:tests", "uncovered:docs"},
				[]task.Event{
					withCriteria("T-9", "tests", "docs"), act("T-9", task.Shipped), act("T-9", task.Started),
					recorded("tests", "docs"), act("T-9", task.Closed), withdrawn("T-9", "it leaks"),
					act("T-9", task.Stopped), act("T-9", task.Started),
				}),
		)

		It("asks nothing again of another task that was answered", func() {
			other := []task.Event{
				withCriteria("V33", "tests"), act("V33", task.Started),
				{Task: "V33", Kind: task.Recorded, Actor: "specs", Results: answers("tests")},
			}
			b := task.Fold(append(other, back()...))
			Expect(refusalNames(task.CloseRefusals(b, "T-9", nil))).To(Equal([]string{"uncovered:tests", "uncovered:docs"}))
			Expect(task.CloseRefusals(b, "V33", nil)).To(BeEmpty())
		})

		It("takes an answer to each, recorded before the close or with it", func() {
			l, d := seeded(repo, back()...)
			Expect(gateRecord(l, d, "T-9", "specs", answers("tests"))).To(Succeed())
			Expect(gateClose(l, reread(l), "T-9", "specs", nil)).
				To(MatchError(And(ContainSubstring("(uncovered:docs)"), Not(ContainSubstring("uncovered:tests")))))

			Expect(gateClose(l, reread(l), "T-9", "specs", answers("docs"))).To(Succeed())
			b := reread(l).Board()
			Expect(b.Status("T-9")).To(Equal(task.StatusDone))
			Expect(b.State("T-9").Forced).To(BeFalse())
			Expect(b.State("T-9").Withdrawal).To(BeNil())
		})

		It("asks for a criterion written since the withdrawal as one nothing ever answered", func() {
			l, d := seeded(repo, back(recorded("tests", "docs"), task.Event{
				Task: "T-9", Kind: task.CriteriaSet, Actor: "dana", Criteria: []task.Criterion{
					{Name: "tests", Text: "they pass"}, {Name: "docs", Text: "they are read"}, {Name: "branch", Text: "it is this branch"},
				},
			})...)
			Expect(gateClose(l, d, "T-9", "specs", nil)).To(MatchError(And(
				ContainSubstring(`nothing answers the criterion "branch" of T-9`),
				Not(ContainSubstring("since the retraction")), Not(ContainSubstring("uncovered:tests")))))
			Expect(gateClose(l, d, "T-9", "specs", answers("branch"))).To(Succeed())
		})

		It("is forced past under the names it always had, with the marks they always left", func() {
			l, d := seeded(repo, back()...)
			waived, err := task.Close(l, d, "T-9", "the controller", nil, "the branch is the same tree")
			Expect(err).NotTo(HaveOccurred())
			Expect(waived).To(Equal([]string{"uncovered:tests", "uncovered:docs"}))

			b := reread(l).Board()
			Expect(b.Status("T-9")).To(Equal(task.StatusDone))
			Expect(b.State("T-9").Forced).To(BeTrue())
			Expect(b.State("T-9").ForcedOver).To(Equal(waived))
			Expect(task.Unlapsed(b, "T-9")).To(Equal(waived), "nothing has answered them since")
		})

		// The gate is asked when somebody closes and never over history. These are
		// logs of a pitmaster that took the old answers for the last close.
		DescribeTable("reads an older log's acceptance on the old answers as it was given",
			func(older []task.Event) {
				older = append(older, withCriteria("V33", "c"), task.DependEvent("V33", []string{"T-9"}, "specs", ""))
				l, d := seeded(repo, older...)

				b := d.Board()
				Expect(b.Status("T-9")).To(Equal(task.StatusDone))
				Expect(b.State("T-9").Withdrawal).To(BeNil())
				Expect(b.Status("V33")).To(Equal(task.StatusReady), "what waits for it may start")
				Expect(rendered(b, task.RenderOpts{Output: task.OutputText})).To(HavePrefix("1 of 2 accepted (50%)"))
				for _, c := range task.NewTask(b, "T-9").Criteria {
					Expect(c.Answered).To(BeTrue(), c.Name)
				}
				Expect(task.Unlapsed(b, "T-9")).To(BeEmpty())
				Expect(recReconcile(task.Records{Events: older}, &recLookup{})).To(BeEmpty())

				Expect(task.Retract(l, d, "T-9", "dana", "once more")).Error().NotTo(HaveOccurred())
				Expect(refusalNames(task.CloseRefusals(reread(l).Board(), "T-9", nil))).
					To(Equal([]string{"uncovered:tests", "uncovered:docs"}))
			},
			Entry("answered throughout", back(act("T-9", task.Closed))),
			Entry("forced past one criterion before that one was answered", []task.Event{
				withCriteria("T-9", "tests", "docs"), act("T-9", task.Started), recorded("tests"),
				forcedOver("T-9", "uncovered:docs"), act("T-9", task.Closed), withdrawn("T-9", "it was not read"),
				recorded("docs"), act("T-9", task.Closed), withdrawn("T-9", "nor by dana"), act("T-9", task.Closed),
			}),
		)
	})

	Describe("taking a task off the board", func() {
		DescribeTable("removes a task nobody has begun, and restores it to where its definition says",
			func(status task.Status, events ...task.Event) {
				l, d := seeded(repo, events...)
				Expect(d.Board().Status("T-9")).To(Equal(status))
				before, _ := d.Board().Def("T-9")
				Expect(task.Remove(l, d, "T-9", "the controller", "nobody will do it")).To(Succeed())

				gone, err := task.FoldLog(l)
				Expect(err).NotTo(HaveOccurred())
				Expect(gone.Board().Status("T-9")).To(Equal(task.StatusRemoved))
				Expect(gone.Board().State("T-9").Removal).To(Equal(
					task.Removal{Actor: "the controller", Reason: "nobody will do it"}))
				Expect(task.Restore(l, gone, "T-9", "the controller", "wanted after all")).To(Succeed())

				back, err := task.FoldLog(l)
				Expect(err).NotTo(HaveOccurred())
				Expect(back.Board().Status("T-9")).To(Equal(status))
				after, _ := back.Board().Def("T-9")
				Expect(after).To(Equal(before))
			},
			Entry("a draft", task.StatusDraft, added("T-9", "no criteria")),
			Entry("a blocked task", task.StatusBlocked, withCriteria("V33", "c"), withCriteria("T-9", "c"),
				task.DependEvent("T-9", []string{"V33"}, "specs", "")),
			Entry("a ready task", task.StatusReady, withCriteria("T-9", "c")),
			Entry("a task whose claim was given up", task.StatusReady,
				withCriteria("T-9", "c"), act("T-9", task.Started), act("T-9", task.Stopped)),
		)

		// Merged work happened whatever has been done with the task since, and a
		// status that has moved on from shipped does not say so.
		DescribeTable("refuses a task whose work has merged, wherever it stands now",
			func(status task.Status, events ...task.Event) {
				l, d := seeded(repo, append([]task.Event{withCriteria("T-9", "c")}, events...)...)
				Expect(d.Board().Status("T-9")).To(Equal(status))
				err := task.Remove(l, d, "T-9", "the controller", "nobody will do it")
				Expect(err).To(MatchError(task.ErrRefused))
				Expect(err).To(MatchError(ContainSubstring("T-9 is " + string(status) +
					", and removing it would hide work that has merged from every total: no verb takes merged work off the board")))
				Expect(l.Read()).To(HaveLen(len(events)+1), "a refused removal was recorded")
			},
			Entry("shipped", task.StatusShipped, act("T-9", task.Shipped)),
			Entry("shipped under a claim", task.StatusShipped, act("T-9", task.Started), act("T-9", task.Shipped)),
			Entry("started since", task.StatusInProgress, act("T-9", task.Shipped), act("T-9", task.Started)),
			Entry("started and given up since", task.StatusShipped,
				act("T-9", task.Shipped), act("T-9", task.Started), act("T-9", task.Stopped)),
			Entry("accepted since", task.StatusDone,
				act("T-9", task.Shipped), act("T-9", task.Started), act("T-9", task.Closed)),
			Entry("removed by a log something else wrote, and restored", task.StatusReady,
				act("T-9", task.Shipped), removed("T-9", "r"), restored("T-9")),
		)

		DescribeTable("refuses a task that has begun or is off the board, naming what gets past it",
			func(want string, events ...task.Event) {
				l, d := seeded(repo, events...)
				err := task.Remove(l, d, "T-9", "the controller", "nobody will do it")
				Expect(err).To(MatchError(task.ErrRefused))
				Expect(err).To(MatchError(ContainSubstring(want)))
				Expect(l.Read()).To(HaveLen(len(events)), "a refused removal was recorded")
			},
			Entry("in progress", "T-9 is in_progress and held by an implementer, so there is work under way: stop gives up the claim",
				withCriteria("T-9", "c"), task.Event{Task: "T-9", Kind: task.Started, Actor: "an implementer"}),
			Entry("accepted", "withdrawing an acceptance is the retract verb",
				withCriteria("T-9", "c"), act("T-9", task.Started), act("T-9", task.Closed)),
			Entry("removed", "T-9 is already removed",
				withCriteria("T-9", "c"), removed("T-9", "r")),
		)

		It("refuses a task live ones depend on, naming each of them and none that is removed", func() {
			l, d := seeded(repo,
				withCriteria("V33", "c"), withCriteria("T-6", "c"),
				withCriteria("T-7", "c"), withCriteria("T-8", "c"), withCriteria("T-9", "c"),
				task.DependEvent("T-6", []string{"V33"}, "specs", ""),
				task.DependEvent("T-7", []string{"V33"}, "specs", ""),
				task.DependEvent("T-8", []string{"V33"}, "specs", ""),
				task.DependEvent("T-9", []string{"V33"}, "specs", ""),
				act("T-6", task.Started), act("T-6", task.Closed),
				removed("T-8", "r"),
			)
			Expect(d.Board().Status("T-6")).To(Equal(task.StatusDone))
			err := task.Remove(l, d, "V33", "the controller", "nobody will do it")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("while these depend on it: T-6, T-7, T-9; undepend drops the edge")))

			Expect(l.AppendAt(l.Tip(), task.UndependEvent("T-6", []string{"V33"}, "specs", ""))).To(Succeed())
			for _, id := range []string{"T-7", "T-9"} {
				Expect(l.AppendAt(l.Tip(), removed(id, "r"))).To(Succeed())
			}
			now, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Remove(l, now, "V33", "the controller", "nobody will do it")).To(Succeed(),
				"what is left depending on it is removed")
		})

		It("refuses to restore a task while one it depends on is removed, naming each", func() {
			l, d := seeded(repo,
				withCriteria("V31", "c"), withCriteria("V32", "c"), withCriteria("V33", "c"), withCriteria("T-9", "c"),
				task.DependEvent("T-9", []string{"V31", "V32", "v33"}, "specs", ""),
				removed("T-9", "r"), removed("V31", "r"), removed("V33", "r"),
			)
			err := task.Restore(l, d, "T-9", "the controller", "wanted after all")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("which are removed: V31, V33; restore them first, or undepend")))

			Expect(l.AppendAt(l.Tip(), restored("V31"))).To(Succeed())
			dropped, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Define(l, dropped, task.UndependEvent("T-9", []string{"V33"}, "specs", ""))).To(Succeed(),
				"undepend works on a removed task")
			now, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Restore(l, now, "T-9", "the controller", "wanted after all")).To(Succeed())
		})

		DescribeTable("refuses to restore a task that was not removed",
			func(status task.Status, events ...task.Event) {
				l, d := seeded(repo, events...)
				err := task.Restore(l, d, "T-9", "the controller", "wanted after all")
				Expect(err).To(MatchError(task.ErrRefused))
				Expect(err).To(MatchError(ContainSubstring("T-9 is " + string(status) + " and was not removed")))
				Expect(l.Read()).To(HaveLen(len(events)), "a refused restore was recorded")
			},
			Entry("a draft", task.StatusDraft, added("T-9", "no criteria")),
			Entry("a blocked task", task.StatusBlocked, withCriteria("V33", "c"), withCriteria("T-9", "c"),
				task.DependEvent("T-9", []string{"V33"}, "specs", "")),
			Entry("a ready task", task.StatusReady, withCriteria("T-9", "c")),
			Entry("a task somebody holds", task.StatusInProgress, withCriteria("T-9", "c"), act("T-9", task.Started)),
			Entry("merged work", task.StatusShipped, withCriteria("T-9", "c"), act("T-9", task.Shipped)),
			Entry("accepted work", task.StatusDone, withCriteria("T-9", "c"), act("T-9", task.Closed)),
		)

		DescribeTable("takes a call that names a task the board holds, an actor and a reason",
			func(call func(l *task.Log, d task.Folded, id, actor, reason string) error) {
				l, d := seeded(repo, withCriteria("T-9", "c"))
				unheld := call(l, d, "GHOST", "specs", "r")
				Expect(unheld).To(MatchError(task.ErrRejected))
				Expect(unheld).To(MatchError(ContainSubstring("the board holds no task GHOST")))
				Expect(call(l, d, "T-9", "specs", " \t")).To(MatchError(ContainSubstring("no reason was given")))
				Expect(call(l, d, "T-9", " ", "r")).To(MatchError(ContainSubstring("no actor was given")))
				Expect(l.Read()).To(HaveLen(1))
			},
			Entry("remove", task.Remove),
			Entry("restore", task.Restore),
		)

		It("loses to a start that landed since the board was read", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"))
			Expect(gateStart(openLog(repo, task.BranchRef(task.DefaultBranch)), d, "T-9", "an implementer")).To(Succeed())
			Expect(task.Remove(l, d, "T-9", "the controller", "nobody will do it")).To(MatchError(task.ErrLostRace))
		})
	})

	Describe("the escape hatch", func() {
		It("waives the act's refusals and records each one, in one compare-and-swap", func() {
			l, d := seeded(repo, added("T-9", "no criteria"))
			before := l.Tip()
			waived, err := task.Start(l, d, "T-9", "an implementer", "the criteria are coming")
			Expect(err).NotTo(HaveOccurred())
			Expect(waived).To(Equal([]string{"incomplete"}))

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(after.Board().Status("T-9")).To(Equal(task.StatusInProgress))
			Expect(after.Board().State("T-9").Forced).To(BeTrue())
			Expect(after.Board().State("T-9").ForcedOver).To(Equal([]string{"incomplete"}))
			Expect(l.Tip()).NotTo(Equal(before))

			// One commit to one event, the override in front of the act it
			// permitted, so a reader of the log meets them in that order.
			events, readErr := l.Read()
			Expect(readErr).NotTo(HaveOccurred())
			last := events[len(events)-2:]
			Expect(last[0].Kind).To(Equal(task.Forced))
			Expect(last[0].Reason).To(Equal("the criteria are coming"))
			Expect(last[0].Overrides).To(Equal("incomplete"))
			Expect(last[1].Kind).To(Equal(task.Started))
		})

		It("waives every refusal standing at that moment, and records one event each", func() {
			l, d := seeded(repo,
				added("V1", "one"), added("V2", "another"), added("T-9", "no criteria"),
				task.DependEvent("T-9", []string{"V1", "V2"}, "specs", ""),
			)
			waived, err := task.Start(l, d, "T-9", "an implementer", "the whole unit was cut")
			Expect(err).NotTo(HaveOccurred())
			Expect(waived).To(Equal([]string{"incomplete", "blocked:V1", "blocked:V2"}),
				"one invocation waived what three forces used to take")

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(after.Board().State("T-9").ForcedOver).
				To(Equal([]string{"incomplete", "blocked:V1", "blocked:V2"}))
		})

		// Point of the whole change: the fact is waived, not the gate that saw
		// it, so the acceptance does not re-raise what the start was forced
		// past. It used to, under the name `close:blocked:V1`.
		It("is not re-raised at the later gate that asks the same question", func() {
			l, d := seeded(repo, added("V1", "one"), withCriteria("T-9", "c"),
				task.DependEvent("T-9", []string{"V1"}, "specs", ""))
			Expect(task.Start(l, d, "T-9", "an implementer", "V1 is not landing this week")).
				Error().NotTo(HaveOccurred())

			started, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			closeErr := gateClose(l, started, "T-9", "an implementer", []task.Result{
				{Criterion: "c", Data: map[string]any{"exit": 0}},
			})
			Expect(closeErr).NotTo(HaveOccurred(), "the acceptance gate re-raised a waived fact")
		})

		It("is an error on an act the gate refused nothing about, and writes nothing", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"))
			before := l.Tip()
			_, err := task.Start(l, d, "T-9", "an implementer", "nothing is holding it")
			Expect(err).To(MatchError(task.ErrNothingToForce))
			Expect(err).NotTo(MatchError(task.ErrRefused),
				"a flag nobody needed must not read as a gate's considered no")
			Expect(l.Tip()).To(Equal(before))
		})

		// THE OTHER QUESTION about a kind, and it is not the carry one: whether
		// a --force may waive a refusal of that kind AT ALL. Every fact a gate
		// raises about a task the board HOLDS is a judgment somebody can take an
		// exception to; `unadded` says the board holds no such task, so there is
		// no judgment to take one to. Pinned per kind, and the answer for one
		// that may not be waived is the act that does get past it.
		DescribeTable("says, per kind, whether a --force waives it at all",
			func(r task.Refusal, want string) {
				Expect(r.Unwaivable()).To(Equal(want), "a --force of %s", r.Name())
			},
			Entry("nobody wrote down what finishing this means",
				task.Refusal{Kind: task.RefusalIncomplete}, ""),
			Entry("a dependency that is not done",
				task.Refusal{Kind: task.RefusalBlocked, Subject: "V33"}, ""),
			Entry("a dependency naming no task",
				task.Refusal{Kind: task.RefusalUndeclared, Subject: "BC-99"}, ""),
			Entry("somebody else holds the claim",
				task.Refusal{Kind: task.RefusalClaimed, Subject: "an implementer"}, ""),
			Entry("nobody is working on it",
				task.Refusal{Kind: task.RefusalUnclaimed}, ""),
			Entry("a criterion nothing answers",
				task.Refusal{Kind: task.RefusalUncovered, Subject: "scripts"}, ""),
			Entry("an edge broken on arrival",
				task.Refusal{Kind: task.RefusalViolated, Subject: "V33"}, ""),
			Entry("a task the board does not hold", task.Refusal{Kind: task.RefusalUnadded},
				"no --force waives it: the way past is add, which is the one act that makes a task exist"),
			Entry("a task already accepted", task.Refusal{Kind: "accepted"},
				"no --force waives it: the way past is retract, which is what withdraws an acceptance"),
			Entry("a removed task", task.Refusal{Kind: "removed"},
				"no --force waives it: the way past is restore, which is what puts a task back on the board"),
		)

		// THE DEFECT: `start <id> --force <why>` on an id the board did not hold
		// SUCCEEDED, exit 0, after printing the two refusals it had just waived.
		// It wrote the board a row for a task nobody added -- claimed, counted
		// in the totals, no title, `forced_over: [unadded, incomplete]` -- and a
		// later `add` of the same id folded it to a draft without ever clearing
		// the mark, so a task that was only ever a typo wore `!forced` for the
		// life of the board (owner, 2026-12-21).
		It("reaches no task the board does not hold, and writes nothing at all", func() {
			l, d := seeded(repo)
			before := l.Tip()
			_, err := task.Start(l, d, "E-9", "an implementer", "it exists somewhere else")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("(unadded)")))
			Expect(err).To(MatchError(ContainSubstring(
				"no --force waives it: the way past is add, which is the one act that makes a task exist")))
			Expect(err).NotTo(MatchError(task.ErrNothingToForce),
				"the board's answer about the task is what it was before the flag was typed")

			Expect(l.Tip()).To(Equal(before), "the board grew a row for a task nobody added")
			after, foldErr := task.FoldLog(l)
			Expect(foldErr).NotTo(HaveOccurred())
			Expect(after.Board().IDs()).To(BeEmpty())
			Expect(after.Board().Has("E-9")).To(BeFalse())
		})

		// The override and the act land together or not at all, so a force that
		// may not record one of its overrides records none of them: the start
		// above met `incomplete` beside `unadded`, and neither was waived. The
		// gate's whole answer is still reported, because the answer did not
		// change -- what the note on the line adds is that the flag reached none
		// of it (gate.go, refused).
		It("waives nothing beside a refusal it cannot waive", func() {
			l, d := seeded(repo)
			_, err := task.Start(l, d, "E-9", "an implementer", "it exists somewhere else")
			Expect(err).To(MatchError(ContainSubstring("(incomplete)")))

			events, readErr := l.Read()
			Expect(readErr).NotTo(HaveOccurred())
			Expect(events).To(BeEmpty(), "a refused force recorded an override")
		})

		// Only the start gate could ever reach it. `close`, `record` and
		// `depend` on a task the board does not hold are refused by the board
		// before a gate is asked, which is a malformed call and not a refusal
		// anybody can force past (board.go, (*working).defined).
		DescribeTable("is not the answer for a verb the board refuses outright",
			func(act func(*task.Log, task.Folded) error) {
				l, d := seeded(repo)
				err := act(l, d)
				Expect(err).To(MatchError(task.ErrRejected))
				Expect(err).NotTo(MatchError(task.ErrRefused))
				Expect(l.Read()).To(BeEmpty())
			},
			Entry("close", func(l *task.Log, d task.Folded) error {
				_, err := task.Close(l, d, "E-9", "an implementer", nil, "it exists somewhere else")
				return err
			}),
			Entry("record", func(l *task.Log, d task.Folded) error {
				_, err := task.Record(l, d, "E-9", "an implementer", []task.Result{
					{Criterion: "c", Data: map[string]any{"exit": 0}},
				}, "it exists somewhere else")
				return err
			}),
			Entry("depend", func(l *task.Log, d task.Folded) error {
				_, err := task.Depend(l, d, "E-9", []string{"V33"}, "an implementer", "", "it exists somewhere else")
				return err
			}),
		)

		// An accepted task has no act for an override to let through: the
		// acceptance stands, and a second one -- or a start of work that is
		// over -- would put in the log an act that did not happen.
		DescribeTable("reaches no act on a task already accepted, and writes nothing at all",
			func(act func(*task.Log, task.Folded, task.Force) error) {
				l, d := seeded(repo, acceptedWith("T-9", "c")...)
				before := l.Tip()
				for _, force := range []task.Force{"", "a second judgment"} {
					err := act(l, d, force)
					Expect(err).To(MatchError(task.ErrRefused), "with --force %q", string(force))
					Expect(err).To(MatchError(ContainSubstring("(accepted)")))
					Expect(err).To(MatchError(ContainSubstring("T-9 is already accepted")))
					Expect(err).To(MatchError(ContainSubstring("no --force waives it: the way past is retract")))
				}
				Expect(plumb(repo, "", "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before))
			},
			Entry("close", func(l *task.Log, d task.Folded, force task.Force) error {
				_, err := task.Close(l, d, "T-9", "somebody else", nil, force)
				return err
			}),
			Entry("start", func(l *task.Log, d task.Folded, force task.Force) error {
				_, err := task.Start(l, d, "T-9", "somebody else", force)
				return err
			}),
			Entry("record", func(l *task.Log, d task.Folded, force task.Force) error {
				_, err := task.Record(l, d, "T-9", "somebody else", []task.Result{
					{Criterion: "c", Data: map[string]any{"exit": 1}},
				}, force)
				return err
			}),
		)

		DescribeTable("reaches no act on a removed task, and writes nothing at all",
			func(act func(*task.Log, task.Folded, task.Force) error) {
				l, d := seeded(repo, withCriteria("T-9", "c"), removed("T-9", "nobody will do it"))
				before := l.Tip()
				for _, force := range []task.Force{"", "I want it"} {
					err := act(l, d, force)
					Expect(err).To(MatchError(task.ErrRefused), "with --force %q", string(force))
					Expect(err).To(MatchError(ContainSubstring("(removed)")))
					Expect(err).NotTo(MatchError(ContainSubstring("(unclaimed)")))
					Expect(err).To(MatchError(ContainSubstring("no --force waives it: the way past is restore")))
				}
				Expect(plumb(repo, "", "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before))
			},
			Entry("close", func(l *task.Log, d task.Folded, force task.Force) error {
				_, err := task.Close(l, d, "T-9", "somebody", []task.Result{
					{Criterion: "c", Data: map[string]any{"exit": 0}},
				}, force)
				return err
			}),
			Entry("start", func(l *task.Log, d task.Folded, force task.Force) error {
				_, err := task.Start(l, d, "T-9", "somebody", force)
				return err
			}),
			Entry("record", func(l *task.Log, d task.Folded, force task.Force) error {
				_, err := task.Record(l, d, "T-9", "somebody", []task.Result{
					{Criterion: "c", Data: map[string]any{"exit": 0}},
				}, force)
				return err
			}),
		)

		It("still reports the override a removed task's result was recorded over", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"))
			_, err := task.Record(l, d, "T-9", "specs", []task.Result{
				{Criterion: "c", Data: map[string]any{"exit": 0}},
			}, "it was run before anybody claimed it")
			Expect(err).NotTo(HaveOccurred())
			Expect(l.AppendAt(l.Tip(), removed("T-9", "r"))).To(Succeed())

			gone, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Unlapsed(gone.Board(), "T-9")).To(Equal([]string{"unclaimed"}))
		})

		// The refusal of a second close is about the act and not about the
		// overrides the first was made over, which go on being reported.
		It("still reports the overrides an acceptance was made over", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"))
			waived, err := task.Close(l, d, "T-9", "specs", nil, "nobody here can answer it")
			Expect(err).NotTo(HaveOccurred())
			Expect(waived).To(Equal([]string{"unclaimed", "uncovered:c"}))

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Unlapsed(after.Board(), "T-9")).To(Equal(waived))
		})

		// THE PRINCIPLE, pinned per kind: a waiver carries when it settled
		// something about the work, and is asked again when it settled something
		// about the moment one act was made in. A table keyed on "is it the same
		// fact" produced a task with no criteria reaching `done` in two commands.
		DescribeTable("carries to a later act only where what it settled is about the work",
			func(name string, want bool) {
				Expect(task.Carries(name)).To(Equal(want), "the override of %s", name)
			},
			Entry("a dependency that is not done", "blocked:V33", true),
			Entry("a dependency naming no task", "undeclared:BC-99", true),
			Entry("a conflicting task in progress", "conflict:V28", false),
			Entry("nobody wrote down what finishing this means", "incomplete", false),
			Entry("nobody is working on it", "unclaimed", false),
			Entry("somebody else holds the claim", "claimed:an implementer", false),
			Entry("a criterion nothing answers", "uncovered:scripts", false),
			Entry("an edge broken on arrival", "violated:V33", false),
			Entry("a task the board does not hold", "unadded", false),
			Entry("a task already accepted", "accepted", false),
			Entry("a removed task", "removed", false),
			Entry("a name an older binary wrote", "start:blocked:V33", false),
		)

		// The hole the mechanical rule left, and the reason the principle is
		// written down rather than the list: a task with no acceptance criteria
		// reached `done` in two commands, with the start's own brief printing
		// the acceptance gate's refusal of it and the close then accepting.
		// Nothing else stands in the way either -- a task with no criteria
		// raises no `uncovered` for anything to catch (owner, 2026-12-21).
		It("does not let a forced start accept a task nothing defines acceptance for", func() {
			l, d := seeded(repo, added("T-9", "no criteria"))
			Expect(task.Start(l, d, "T-9", "an implementer", "the criteria are coming")).
				Error().NotTo(HaveOccurred())

			started, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Unlapsed(started.Board(), "T-9")).To(Equal([]string{"incomplete"}),
				"the condition it was taken over still holds, which is the audit answer")

			closeErr := gateClose(l, started, "T-9", "an implementer", nil)
			Expect(closeErr).To(MatchError(task.ErrRefused))
			Expect(closeErr).To(MatchError(ContainSubstring("(incomplete)")))
			Expect(started.Board().Status("T-9")).To(Equal(task.StatusInProgress))
		})

		// An override of one agent's stale claim is not an override of the next
		// agent's live one, which is what RefusalClaimed is named for its
		// claimant to say. Before the carry rule the first override covered the
		// SAME actor's next claim, under the old names as well as the new.
		It("does not let an override of one claim cover that actor's next one", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"), act("T-9", task.Started))
			Expect(task.Start(l, d, "T-9", "the second", "the first agent died")).
				Error().NotTo(HaveOccurred())

			stolen, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Start(l, stolen, "T-9", "specs", "the second agent died too")).
				Error().NotTo(HaveOccurred())

			back, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(back.Board().State("T-9").Claimant).To(Equal("specs"))
			err = gateStart(l, back, "T-9", "the second")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("(claimed:specs)")))
			Expect(back.Board().State("T-9").ForcedOver).To(ContainElement("claimed:specs"))
			Expect(task.Unlapsed(back.Board(), "T-9")).To(BeEmpty(), "each start it covered has landed")
		})

		// An acceptance withdrawn and made again is a second judgment, and the
		// expectation in between is that the criterion got an answer. Before the
		// carry rule the first close's override covered the second.
		It("does not let a forced acceptance cover the one after a withdrawal", func() {
			l, d := seeded(repo, withCriteria("T-9", "scripts"), act("T-9", task.Started))
			Expect(task.Close(l, d, "T-9", "the controller", nil, "the check is gone")).
				Error().NotTo(HaveOccurred())

			accepted, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Retract(l, accepted, "T-9", "the controller", "it was wrong")).
				Error().NotTo(HaveOccurred())

			withdrawn, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			closeErr := gateClose(l, withdrawn, "T-9", "the controller", nil)
			Expect(closeErr).To(MatchError(task.ErrRefused))
			Expect(closeErr).To(MatchError(ContainSubstring("(uncovered:scripts)")))
		})

		It("is no override at all when its reason is whitespace", func() {
			l, d := seeded(repo, added("T-9", "no criteria"))
			Expect(task.Start(l, d, "T-9", "an implementer", "   ")).Error().
				To(MatchError(task.ErrRefused), "a force with no reason is no force")
		})

		It("lapses on its own once the refusal stops holding", func() {
			b := task.Fold([]task.Event{
				added("T-9", "no criteria"),
				{Task: "T-9", Kind: task.Forced, Actor: "the owner", Overrides: "incomplete", Reason: "coming"},
			})
			Expect(task.Unlapsed(b, "T-9")).To(Equal([]string{"incomplete"}))

			settled := task.Fold([]task.Event{
				added("T-9", "no criteria"),
				{Task: "T-9", Kind: task.Forced, Actor: "the owner", Overrides: "incomplete", Reason: "coming"},
				task.CriteriaEvent("T-9", []task.Criterion{{Name: "c", Text: "t"}}, "specs", ""),
			})
			Expect(task.Unlapsed(settled, "T-9")).To(BeEmpty(), "the hatch closed behind itself")
			Expect(settled.State("T-9").Forced).To(BeTrue(), "and the record of it never lapses")
		})

		It("covers the refusal it names and no other", func() {
			b := task.Fold([]task.Event{
				added("V1", "one"), added("V2", "another"),
				withCriteria("T-9", "c"),
				task.DependEvent("T-9", []string{"V1", "V2"}, "specs", ""),
				{Task: "T-9", Kind: task.Forced, Actor: "the owner", Overrides: "blocked:V1", Reason: "because"},
			})
			Expect(task.Unlapsed(b, "T-9")).To(Equal([]string{"blocked:V1"}))
			// V1's refusal is covered; V2's still holds the task, which is what
			// a refusal carrying its subject is for.
			Expect(refusalNames(task.StartRefusals(b, "T-9"))).To(ContainElement("blocked:V2"))
		})

		// Decision taken with the change: no board had been converted, nothing
		// is read around, and the direction of the break is the fail-safe one.
		It("does not match a name recorded before the fact became the identity", func() {
			b := task.Fold([]task.Event{
				added("V1", "one"), withCriteria("T-9", "c"),
				task.DependEvent("T-9", []string{"V1"}, "specs", ""),
				{
					Task: "T-9", Kind: task.Forced, Actor: "the owner",
					Overrides: "start:blocked:V1", Reason: "written by an older binary",
				},
			})
			Expect(b.State("T-9").ForcedOver).To(Equal([]string{"start:blocked:V1"}),
				"the old name is still read, and still printed")
			Expect(task.Unlapsed(b, "T-9")).To(BeEmpty(), "it covers nothing a gate raises now")
			Expect(refusalNames(task.StartRefusals(b, "T-9"))).To(ContainElement("blocked:V1"))
		})
	})

	// The one gate that asks about the act rather than about where a task
	// stands. Before it, declaring a dependency onto work already begun was
	// accepted in silence and bit at the close.
	Describe("the dependency gate", func() {
		DescribeTable("refuses an edge onto work already begun, waiting on what is not done",
			func(dependent task.Status, events ...task.Event) {
				b := task.Fold(append([]task.Event{added("V1", "unfinished")}, events...))
				Expect(b.Status("T-9")).To(Equal(dependent))
				Expect(refusalNames(task.DependRefusals(b, "T-9", []string{"V1"}))).
					To(Equal([]string{"violated:V1"}))
			},
			Entry("one somebody is working on", task.StatusInProgress,
				withCriteria("T-9", "c"), act("T-9", task.Started)),
			Entry("one whose work merged", task.StatusShipped,
				withCriteria("T-9", "c"), act("T-9", task.Shipped)),
			Entry("one already accepted", task.StatusDone,
				withCriteria("T-9", "c"), act("T-9", task.Started), act("T-9", task.Closed)),
		)

		DescribeTable("refuses nothing where the edge is not broken on arrival",
			func(events ...task.Event) {
				b := task.Fold(events)
				Expect(task.DependRefusals(b, "T-9", []string{"V1"})).To(BeEmpty())
			},
			Entry("a dependent nobody has begun work on",
				added("V1", "unfinished"), withCriteria("T-9", "c")),
			Entry("a dependency that is done",
				withCriteria("V1", "c"), act("V1", task.Started), act("V1", task.Closed),
				withCriteria("T-9", "c"), act("T-9", task.Started)),
		)

		It("writes nothing when it refuses, and --force records the override", func() {
			l, d := seeded(repo, added("V1", "unfinished"),
				withCriteria("T-9", "c"), act("T-9", task.Started))
			before := l.Tip()
			_, err := task.Depend(l, d, "T-9", []string{"V1"}, "the controller", "", "")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("(violated:V1)")))
			Expect(l.Tip()).To(Equal(before))

			waived, err := task.Depend(l, d, "T-9", []string{"V1"}, "the controller",
				"the plan changed under it", "V1 was found to be a prerequisite late")
			Expect(err).NotTo(HaveOccurred())
			Expect(waived).To(Equal([]string{"violated:V1"}))

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			def, _ := after.Board().Def("T-9")
			Expect(def.Dependencies).To(Equal([]string{"V1"}))
			Expect(after.Board().State("T-9").Forced).To(BeTrue(),
				"the act looks exactly like a forced start on a blocked task")
		})

		// An edge removed and declared again is its own decision: the fact is
		// about the act, so no override of it reaches a later one. This was the
		// one widening nobody reported -- it was a choice made when the rule was
		// mechanical, and the principle overturns it.
		It("does not let an override of one edge cover the same edge declared again", func() {
			l, d := seeded(repo, added("V1", "unfinished"),
				withCriteria("T-9", "c"), act("T-9", task.Started))
			Expect(task.Depend(l, d, "T-9", []string{"V1"}, "the controller", "",
				"V1 was found to be a prerequisite late")).Error().NotTo(HaveOccurred())

			declared, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Define(l, declared,
				task.UndependEvent("T-9", []string{"V1"}, "the controller", "dropped"))).To(Succeed())

			dropped, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			_, err = task.Depend(l, dropped, "T-9", []string{"V1"}, "the controller", "", "")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("(violated:V1)")))
		})

		// Load-bearing: if violated and blocked were one fact, waiving the edge
		// would waive the wait, and a dependency added late would gate nothing.
		It("waives violated and not the blocked the edge creates", func() {
			l, d := seeded(repo, added("V1", "unfinished"),
				withCriteria("T-9", "c"), act("T-9", task.Started))
			Expect(task.Depend(l, d, "T-9", []string{"V1"}, "the controller", "",
				"V1 was found to be a prerequisite late")).Error().NotTo(HaveOccurred())

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(after.Board().State("T-9").ForcedOver).To(Equal([]string{"violated:V1"}))
			Expect(task.Unlapsed(after.Board(), "T-9")).To(BeEmpty(),
				"no reading of a board raises the fact, so the override never reads as standing")

			closeErr := gateClose(l, after, "T-9", "an implementer", []task.Result{
				{Criterion: "c", Data: map[string]any{"exit": 0}},
			})
			Expect(closeErr).To(MatchError(task.ErrRefused))
			Expect(closeErr).To(MatchError(ContainSubstring("(blocked:V1)")))
		})

		// What a definition is, is never a gate's answer: an override must not
		// reach a cycle or an edge to an id nothing declares.
		DescribeTable("leaves what is wrong with the definition to the board, which no force reaches",
			func(on []string, want string) {
				l, d := seeded(repo, withCriteria("V1", "c"), withCriteria("T-9", "c"),
					task.DependEvent("V1", []string{"T-9"}, "specs", ""), act("T-9", task.Started))
				_, err := task.Depend(l, d, "T-9", on, "the controller", "", "waive it anyway")
				Expect(err).To(MatchError(task.ErrRejected), want)
				Expect(err).To(MatchError(ContainSubstring(want)))
			},
			Entry("an edge that would close a cycle", []string{"V1"}, "cycle"),
			Entry("an edge to an id nothing declares", []string{"BC-99"}, "no definition declares"),
		)
	})

	Describe("every act", func() {
		It("refuses a call that names no actor, as a usage error", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"))
			Expect(gateStart(l, d, "T-9", " ")).To(MatchError(ContainSubstring("no actor")))
			Expect(gateStart(l, d, " ", "specs")).To(MatchError(ContainSubstring("no task")))
		})

		It("refuses an id or an actor the reader would refuse, before anything is written", func() {
			// Symmetry: the gate applies the decoder's own rules, so a verb
			// cannot write what the fold will not read back.
			l, d := seeded(repo, withCriteria("T-9", "c"))
			Expect(gateStart(l, d, "T-9", "opus:worker-3")).To(MatchError(ContainSubstring("refusal")))
			Expect(gateStart(l, d, "T 9", "specs")).To(MatchError(ContainSubstring("shell splits")))

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events).To(HaveLen(1), "a refused call wrote something")
		})

		It("appends at the tip the decision was made against, so a lost race writes nothing", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"))
			other, err := task.OpenLog(repo, task.BranchRef(task.DefaultBranch))
			Expect(err).NotTo(HaveOccurred())
			otherFolded, err := task.FoldLog(other)
			Expect(err).NotTo(HaveOccurred())

			Expect(gateStart(l, d, "T-9", "the first")).To(Succeed())
			Expect(gateStart(other, otherFolded, "T-9", "the second")).To(MatchError(task.ErrLostRace))

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(after.Board().State("T-9").Claimant).To(Equal("the first"))
		})
	})

	Describe("a refusal's rendering", func() {
		It("neutralizes the sentence, because the log is a branch people push to", func() {
			r := task.Refusal{
				Kind: "incomplete",
				Msg:  "T-9\x1b[2K is a task whose criterion text forges a line",
			}
			Expect(r.String()).To(ContainSubstring(`\x1b`))
			Expect(r.String()).NotTo(ContainSubstring("\x1b"))
			Expect(r.String()).To(ContainSubstring("(incomplete)"), "the name is quoted back verbatim")
		})

		It("prints a subject as it stands, which the decoder is what makes safe", func() {
			// A subject is an id, an actor or a criterion's name, and an event
			// carrying one a terminal would act on does not decode at all
			// (event.go, Event.validate). So the name a force has to quote
			// back is printed verbatim, and the spec that keeps that honest is
			// the decoder's.
			b := task.Fold([]task.Event{
				withCriteria("T-9", "gc-column"),
				{Task: "T-9", Kind: task.Started, Actor: "an implementer"},
			})
			refusals := task.StartRefusals(b, "T-9")
			Expect(refusalNames(refusals)).To(Equal([]string{"claimed:an implementer"}))
			Expect(refusals[0].String()).To(ContainSubstring("(claimed:an implementer)"))
		})
	})
})
