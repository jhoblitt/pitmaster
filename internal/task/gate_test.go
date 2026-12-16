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
				"start:incomplete", "start:blocked:V33", "start:claimed:specs",
			}))
		})

		It("refuses a task the board does not hold", func() {
			Expect(refusalNames(task.StartRefusals(task.Fold(nil), "T-9"))).
				To(ContainElement("start:unadded"))
		})

		It("names a dangling dependency as undeclared rather than blocked", func() {
			b := task.Fold([]task.Event{
				task.AddEvent(task.Def{
					ID: "T-9", Title: "t", Dependencies: []string{"BC-99"},
					Criteria: []task.Criterion{{Name: "c", Text: "t"}},
				}, "specs", ""),
			})
			Expect(refusalNames(task.StartRefusals(b, "T-9"))).To(Equal([]string{"start:undeclared:BC-99"}))
		})

		It("lets a start through and records the criteria it was made against", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"))
			Expect(task.Start(l, d, "T-9", "an implementer")).To(Succeed())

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
			err := task.Start(l, d, "T-9", "an implementer")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("start:incomplete")))

			events, readErr := l.Read()
			Expect(readErr).NotTo(HaveOccurred())
			Expect(events).To(HaveLen(1), "the refusal appended something")
		})

		It("finds a merged task startable, which is how somebody else's work is accepted", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"), act("T-9", task.Shipped))
			Expect(task.Start(l, d, "T-9", "the controller")).To(Succeed())
		})
	})

	Describe("the acceptance gate", func() {
		It("refuses a criterion nothing answers, by name", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "gc-column", "scripts"), act("T-9", task.Started),
			})
			Expect(refusalNames(task.CloseRefusals(b, "T-9", nil))).To(Equal([]string{
				"close:uncovered:gc-column", "close:uncovered:scripts",
			}))
		})

		It("counts the results of the act in hand as answers", func() {
			b := task.Fold([]task.Event{
				withCriteria("T-9", "gc-column", "scripts"), act("T-9", task.Started),
			})
			recording := []task.Result{{Criterion: "gc-column", Data: map[string]any{"exit": 0}}}
			Expect(refusalNames(task.CloseRefusals(b, "T-9", recording))).
				To(Equal([]string{"close:uncovered:scripts"}))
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
			Expect(refusalNames(task.CloseRefusals(b, "T-9", nil))).To(ContainElement("close:unclaimed"))
		})

		It("accepts, pinning the criteria the judgment was made against", func() {
			tree := treeOf(repo)
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			Expect(task.Close(l, d, "T-9", "the controller", []task.Result{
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
			Expect(task.Close(l, d, "T-9", "the controller", []task.Result{
				{Criterion: "gc-column", Data: map[string]any{"exit": 1}},
			})).To(Succeed())
		})

		It("refuses evidence that names a criterion the task does not declare", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			Expect(task.Close(l, d, "T-9", "the controller", []task.Result{
				{Criterion: "scripts", Data: map[string]any{"exit": 0}},
			})).To(MatchError(ContainSubstring("does not declare")))
		})
	})

	Describe("recording an answer at a time", func() {
		It("leaves the task in progress and keeps the latest answer", func() {
			monday, wednesday := treeOf(repo), emptyTreeOf(repo)
			l, d := seeded(repo, withCriteria("T-9", "gc-column", "scripts"), act("T-9", task.Started))
			Expect(task.Record(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Tree: monday, Data: map[string]any{"exit": 1}},
			})).To(Succeed())

			mid, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(mid.Board().Status("T-9")).To(Equal(task.StatusInProgress))

			Expect(task.Record(l, mid, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Tree: wednesday, Data: map[string]any{"exit": 0}},
			})).To(Succeed())

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			answer, _ := after.Board().Answer("T-9", "gc-column")
			Expect(answer.Tree).To(Equal(wednesday))
			Expect(refusalNames(task.CloseRefusals(after.Board(), "T-9", nil))).
				To(Equal([]string{"close:uncovered:scripts"}), "Monday's answer is not erased, and Wednesday's is read")
		})

		It("refuses a result with no data, which would answer a criterion and say nothing", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			Expect(task.Record(l, d, "T-9", "an implementer", []task.Result{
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
				err := task.Record(l, d, "T-9", "an implementer", []task.Result{
					{Criterion: "gc-column", Data: map[string]any{"exit": 0}},
				})
				Expect(err).To(MatchError(task.ErrRefused))
				Expect(err).To(MatchError(ContainSubstring("(record:unclaimed)")))
				Expect(l.Tip()).To(Equal(before), "a refusal writes nothing")
				Expect(refusalNames(task.RecordRefusals(d.Board(), "T-9"))).To(Equal([]string{"record:unclaimed"}))
			},
			Entry("one nobody has started", withCriteria("T-9", "gc-column")),
			Entry("one whose claim was given up", withCriteria("T-9", "gc-column"),
				act("T-9", task.Started), task.Event{Task: "T-9", Kind: task.Stopped, Actor: "specs", Reason: "handing it back"}),
			Entry("one that merged and is waiting to be accepted", withCriteria("T-9", "gc-column"),
				act("T-9", task.Started), act("T-9", task.Shipped)),
			Entry("one already accepted", withCriteria("T-9", "gc-column"),
				act("T-9", task.Started),
				task.Event{Task: "T-9", Kind: task.Recorded, Actor: "specs", Results: []task.Result{
					{Criterion: "gc-column", Data: map[string]any{"exit": 0}},
				}},
				act("T-9", task.Closed)),
		)

		It("takes a force of its own, and that force does not let the acceptance past", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"))
			Expect(task.Force(l, d, task.OpRecord, "T-9", "the owner",
				"the run happened before the claim was given up", "record:unclaimed")).To(Succeed())

			forced, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Unlapsed(forced.Board(), "T-9")).To(ContainElement("record:unclaimed"),
				"an override no list asks about is reported lapsed the moment it is written")
			Expect(task.Record(l, forced, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Data: map[string]any{"exit": 0}},
			})).To(Succeed())

			// The whole reason the refusal is the verb's rather than the
			// acceptance gate's: one override must not accept a task nobody
			// ever claimed.
			recorded, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			closeErr := task.Close(l, recorded, "T-9", "an implementer", nil)
			Expect(closeErr).To(MatchError(task.ErrRefused))
			Expect(closeErr).To(MatchError(ContainSubstring("(close:unclaimed)")))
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

			Expect(task.Record(l, d, "T-9", "an implementer", absent)).
				To(MatchError(ContainSubstring("does not hold")))
			Expect(task.Close(l, d, "T-9", "the controller", absent)).
				To(MatchError(ContainSubstring("does not hold")))
		})

		// It is the call being malformed and not the board saying no: a force
		// over "the object is not here" would record an override of a fact.
		It("is the call being malformed rather than a gate refusing", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			err := task.Record(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Tree: absentTree, Data: map[string]any{"exit": 0}},
			})
			Expect(err).To(MatchError(task.ErrRejected))
			Expect(err).NotTo(MatchError(task.ErrRefused))
		})

		It("writes nothing when it refuses, the log being where an answer is kept", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			before := l.Tip()
			Expect(task.Record(l, d, "T-9", "an implementer", []task.Result{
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
			Expect(task.Record(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Tree: tree[:7], Data: map[string]any{"exit": 0}},
			})).To(MatchError(task.ErrRejected))
		})

		It("is refused when it is not an object id at all", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			for _, tree := range []string{
				"--upload-pack=whatever", "main", strings.Repeat("z", 40),
			} {
				Expect(task.Record(l, d, "T-9", "an implementer", []task.Result{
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
			Expect(task.Record(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Tree: commit, Data: map[string]any{"exit": 0}},
			})).To(Succeed())

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			answer, _ := after.Board().Answer("T-9", "gc-column")
			Expect(answer.Tree).To(Equal(commit))
		})

		It("is optional: a task with no code has no tree, and forcing one would mean a lie", func() {
			l, d := seeded(repo, withCriteria("T-9", "gc-column"), act("T-9", task.Started))
			Expect(task.Record(l, d, "T-9", "an implementer", []task.Result{
				{Criterion: "gc-column", Data: map[string]any{"attest": "the check was withdrawn"}},
			})).To(Succeed())
		})
	})

	Describe("the verb a refusal's name begins with", func() {
		DescribeTable("is read out of the refusal, so a force does not name it twice",
			func(refusal string, want task.Op) {
				op, err := task.OpOf(refusal)
				Expect(err).NotTo(HaveOccurred())
				Expect(op).To(Equal(want))
			},
			Entry("a start refusal with a subject", "start:blocked:T-7", task.OpStart),
			Entry("a start refusal with none", "start:incomplete", task.OpStart),
			Entry("a record refusal", "record:unclaimed", task.OpRecord),
			Entry("an acceptance refusal", "close:uncovered:scripts", task.OpClose),
		)

		DescribeTable("is an error when it is no verb this binary raises a refusal for",
			func(refusal string) {
				_, err := task.OpOf(refusal)
				Expect(err).To(HaveOccurred())
				Expect(err).NotTo(MatchError(task.ErrRefused),
					"a typo must not read as a gate's considered no")
			},
			Entry("a name with no separator at all", "incomplete"),
			Entry("a verb nobody has", "frobnicate:incomplete"),
			Entry("a verb that raises no refusal", "stop:unclaimed"),
			Entry("nothing", ""),
		)
	})

	// The sentence a person reads names the gate the design names, and the
	// refusal's own name begins with the verb they typed and quote back to a
	// force. The two differ for `close`, and before this they did not: the
	// program called it "the close gate" in a refusal and "the acceptance gate"
	// in the brief printed beside it (cli/brief.go, writeExceptions).
	Describe("the name a refusal's sentence gives the gate", func() {
		It("is the design's for both gates, whatever the refusal's prefix is", func() {
			l, d := seeded(repo, withCriteria("T-9", "scripts"))
			Expect(task.Start(l, d, "T-9", "an implementer")).To(Succeed())

			started, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			closeErr := task.Close(l, started, "T-9", "an implementer", nil)
			Expect(closeErr).To(MatchError(ContainSubstring("the acceptance gate refuses T-9")))
			Expect(closeErr).To(MatchError(ContainSubstring("(close:uncovered:scripts)")))
			Expect(closeErr.Error()).NotTo(ContainSubstring("close gate"))

			blocked, _ := seeded(repo, withCriteria("V1", "c"), withCriteria("V2", "c"),
				task.DependEvent("V2", []string{"V1"}, "specs", ""))
			again, err := task.FoldLog(blocked)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Start(blocked, again, "V2", "an implementer")).
				To(MatchError(ContainSubstring("the start gate refuses V2")))
		})

		It("is the verb for a record, which asks the acceptance gate's question and is no gate", func() {
			l, d := seeded(repo, withCriteria("T-9", "scripts"))
			err := task.Record(l, d, "T-9", "an implementer", []task.Result{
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
			Expect(task.Start(l, started, "T-9", "an implementer")).To(Succeed())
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

	Describe("the escape hatch", func() {
		It("records an override, and the act that follows finds the refusal covered", func() {
			l, d := seeded(repo, added("T-9", "no criteria"))
			Expect(task.Force(l, d, task.OpStart, "T-9", "the owner", "the criteria are coming", "start:incomplete")).
				To(Succeed())

			forced, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Start(l, forced, "T-9", "an implementer")).To(Succeed())

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(after.Board().State("T-9").Forced).To(BeTrue())
			Expect(task.Unlapsed(after.Board(), "T-9")).To(Equal([]string{"start:incomplete"}))
		})

		It("refuses a force naming a refusal the gate did not raise, and says what it did raise", func() {
			l, d := seeded(repo, added("T-9", "no criteria"))
			err := task.Force(l, d, task.OpStart, "T-9", "the owner", "because", "start:blocked:V33")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("start:incomplete")))
		})

		It("refuses an operation this binary does not have as a usage error, not a refusal", func() {
			l, d := seeded(repo, added("T-9", "t"))
			err := task.Force(l, d, "frobnicate", "T-9", "the owner", "because", "frobnicate:incomplete")
			Expect(err).NotTo(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("raises none")))
		})

		It("lapses on its own once the refusal stops holding", func() {
			b := task.Fold([]task.Event{
				added("T-9", "no criteria"),
				{Task: "T-9", Kind: task.Forced, Actor: "the owner", Overrides: "start:incomplete", Reason: "coming"},
			})
			Expect(task.Unlapsed(b, "T-9")).To(Equal([]string{"start:incomplete"}))

			settled := task.Fold([]task.Event{
				added("T-9", "no criteria"),
				{Task: "T-9", Kind: task.Forced, Actor: "the owner", Overrides: "start:incomplete", Reason: "coming"},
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
				{Task: "T-9", Kind: task.Forced, Actor: "the owner", Overrides: "start:blocked:V1", Reason: "because"},
			})
			Expect(task.Unlapsed(b, "T-9")).To(Equal([]string{"start:blocked:V1"}))
			// V1's refusal is covered; V2's still holds the task, which is what
			// a refusal carrying its subject is for.
			Expect(refusalNames(task.StartRefusals(b, "T-9"))).To(ContainElement("start:blocked:V2"))
		})
	})

	Describe("every act", func() {
		It("refuses a call that names no actor, as a usage error", func() {
			l, d := seeded(repo, withCriteria("T-9", "c"))
			Expect(task.Start(l, d, "T-9", " ")).To(MatchError(ContainSubstring("no actor")))
			Expect(task.Start(l, d, " ", "specs")).To(MatchError(ContainSubstring("no task")))
		})

		It("refuses an id or an actor the reader would refuse, before anything is written", func() {
			// Symmetry: the gate applies the decoder's own rules, so a verb
			// cannot write what the fold will not read back.
			l, d := seeded(repo, withCriteria("T-9", "c"))
			Expect(task.Start(l, d, "T-9", "opus:worker-3")).To(MatchError(ContainSubstring("refusal")))
			Expect(task.Start(l, d, "T 9", "specs")).To(MatchError(ContainSubstring("shell splits")))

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

			Expect(task.Start(l, d, "T-9", "the first")).To(Succeed())
			Expect(task.Start(other, otherFolded, "T-9", "the second")).To(MatchError(task.ErrLostRace))

			after, err := task.FoldLog(l)
			Expect(err).NotTo(HaveOccurred())
			Expect(after.Board().State("T-9").Claimant).To(Equal("the first"))
		})
	})

	Describe("a refusal's rendering", func() {
		It("neutralizes the sentence, because the log is a branch people push to", func() {
			r := task.Refusal{
				Op: task.OpStart, Kind: "incomplete",
				Msg: "T-9\x1b[2K is a task whose criterion text forges a line",
			}
			Expect(r.String()).To(ContainSubstring(`\x1b`))
			Expect(r.String()).NotTo(ContainSubstring("\x1b"))
			Expect(r.String()).To(ContainSubstring("(start:incomplete)"), "the name is quoted back verbatim")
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
			Expect(refusalNames(refusals)).To(Equal([]string{"start:claimed:an implementer"}))
			Expect(refusals[0].String()).To(ContainSubstring("(start:claimed:an implementer)"))
		})
	})
})
