package task_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// register puts a Registered event in the log for each task. Every spec below
// starts there: the fold reports no status for a task the log never
// registered, so a gate spec that skipped it would be deciding about a task
// the board does not hold.
func register(l *task.Log, ids ...string) {
	GinkgoHelper()
	for _, id := range ids {
		Expect(l.AppendAt(l.Tip(), task.Event{Task: id, Kind: task.Registered, Actor: "the owner"})).To(Succeed())
	}
}

// folded reads the log and folds it, failing the spec on a log that is not
// whole.
func folded(l *task.Log) task.Folded {
	GinkgoHelper()
	d, err := task.FoldLog(l)
	Expect(err).NotTo(HaveOccurred())
	return d
}

// stateOf is one task's state as the log now folds, read fresh rather than
// taken from a read a gate already decided against.
func stateOf(l *task.Log, id string) task.State {
	GinkgoHelper()
	return folded(l).States()[id]
}

// refusalNames is what a force would have to quote for each refusal, which
// is the part of a Refusal that is frozen.
func refusalNames(refusals []task.Refusal) []string {
	names := make([]string, 0, len(refusals))
	for _, r := range refusals {
		names = append(names, r.Name())
	}
	return names
}

var _ = Describe("the claim gate", func() {
	var (
		repo string
		ref  string
		l    *task.Log
		defs map[string]task.Def
		g    task.Graph
	)

	BeforeEach(func() {
		repo = logRepo()
		ref = task.BranchRef(task.DefaultBranch)
		l = openLog(repo, ref)
		defs = defsWith(map[string][]task.Blocker{"V1": nil, "V2": nil})
		g, _ = graphOf(defs)
	})

	Describe("ClaimRefusals", func() {
		It("raises nothing for a registered task with criteria and no prerequisite", func() {
			register(l, "V1", "V2")

			Expect(task.ClaimRefusals(g, defs, folded(l).States(), "V1")).To(BeEmpty())
		})

		It("refuses an unresolved claim blocker, naming it", func() {
			defs = defsWith(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			register(l, "V1", "V2")

			refusals := task.ClaimRefusals(g, defs, folded(l).States(), "V1")
			Expect(refusalNames(refusals)).To(ConsistOf("claim:blocked:V2"))
			Expect(refusals[0].Msg).To(ContainSubstring("V2"))
			Expect(refusals[0].Subject).To(Equal("V2"))
		})

		It("names each unresolved prerequisite separately, so forcing past one leaves the next", func() {
			defs = defsWith(map[string][]task.Blocker{
				"V1": {claim("V2", task.ReleaseDone), claim("V3", task.ReleaseDone)},
				"V2": nil,
				"V3": nil,
			})
			g, _ = graphOf(defs)
			register(l, "V1", "V2", "V3")

			Expect(refusalNames(task.ClaimRefusals(g, defs, folded(l).States(), "V1"))).
				To(ConsistOf("claim:blocked:V2", "claim:blocked:V3"))
		})

		It("refuses a task whose blocker list was not read in full", func() {
			// A flagged declaration takes no blockers at all, so the task
			// looks unblocked to every query. The gate cannot know what it
			// waits for, and the design fails safe towards blocked.
			g, _ = graphOf(defs, task.Finding{Kind: task.FindingFlagged, Task: "V1", Loc: "plans/V.md:7"})
			register(l, "V1", "V2")

			refusals := task.ClaimRefusals(g, defs, folded(l).States(), "V1")
			Expect(refusalNames(refusals)).To(ConsistOf("claim:incomplete"))
			Expect(refusals[0].Msg).To(ContainSubstring("V1"))
		})

		It("refuses a task with no criteria, naming it", func() {
			defs = bareDefs(map[string][]task.Blocker{"V1": nil})
			g, _ = graphOf(defs)
			register(l, "V1")

			refusals := task.ClaimRefusals(g, defs, folded(l).States(), "V1")
			Expect(refusalNames(refusals)).To(ConsistOf("claim:criteria"))
			Expect(refusals[0].Msg).To(ContainSubstring("V1"))
		})

		It("refuses a task no definition declares under the same refusal", func() {
			register(l, "GONE")

			refusals := task.ClaimRefusals(g, defs, folded(l).States(), "GONE")
			Expect(refusalNames(refusals)).To(ConsistOf("claim:criteria"))
			Expect(refusals[0].Msg).To(ContainSubstring("no definition"))
		})

		It("refuses a claimed task, naming the claimant", func() {
			register(l, "V1", "V2")
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())

			refusals := task.ClaimRefusals(g, defs, folded(l).States(), "V1")
			Expect(refusalNames(refusals)).To(ConsistOf("claim:claimed:alice"))
			Expect(refusals[0].Msg).To(ContainSubstring("alice"))
		})

		It("does not refuse a merged task an earlier claim named, which is the acceptance path", func() {
			// All 18 ships the migration backfills are accepted by claiming
			// them, and a task that was claimed before it merged still
			// carries that claimant. Keying the refusal on the claimant
			// rather than on a live claim would make acceptance unreachable.
			register(l, "V1", "V2")
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "V1", Kind: task.Shipped, Actor: "ci"})).To(Succeed())

			Expect(stateOf(l, "V1").Claimant).To(Equal("alice"))
			Expect(task.ClaimRefusals(g, defs, folded(l).States(), "V1")).To(BeEmpty())
		})

		It("ignores an acceptance blocker, which holds the close and not the start", func() {
			defs = defsWith(map[string][]task.Blocker{"V1": {onClose("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			register(l, "V1", "V2")

			Expect(task.ClaimRefusals(g, defs, folded(l).States(), "V1")).To(BeEmpty())
		})

		It("raises every reason at once, not the first", func() {
			// A force overrides one refusal at a time, so an implementer
			// meeting three of them needs all three rather than one per
			// round trip.
			defs = bareDefs(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs, task.Finding{Kind: task.FindingDuplicate, Task: "V1", Loc: "plans/V.md:7"})
			register(l, "V1", "V2")

			Expect(refusalNames(task.ClaimRefusals(g, defs, folded(l).States(), "V1"))).
				To(ConsistOf("claim:incomplete", "claim:criteria", "claim:blocked:V2"))
		})

		It("gives a refusal a name built from its frozen parts and not from its wording", func() {
			r := task.Refusal{Op: task.OpClaim, Kind: task.RefusalBlocked, Subject: "V2", Msg: "whatever it says today"}

			Expect(r.Name()).To(Equal("claim:blocked:V2"))
			Expect(r.String()).To(ContainSubstring("whatever it says today"))
			Expect(r.String()).To(ContainSubstring("claim:blocked:V2"))
		})
	})

	Describe("Claim", func() {
		BeforeEach(func() {
			register(l, "V1", "V2")
		})

		It("records the claim at the tip the decision was made against", func() {
			d := folded(l)

			Expect(task.Claim(l, d, g, defs, "V1", "alice")).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			last := events[len(events)-1]
			Expect(last.Kind).To(Equal(task.Claimed))
			Expect(last.Task).To(Equal("V1"))
			Expect(last.Actor).To(Equal("alice"))
			Expect(last.Parent).To(Equal(d.Tip()))
			Expect(task.Fold(events)["V1"]).To(Equal(task.State{
				Status: task.StatusInProgress, Claimant: "alice",
			}))
		})

		It("pins the definition the claim was made against", func() {
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events[len(events)-1].DefHash).To(Equal(defs["V1"].Hash()))
		})

		It("refuses the claim the gate refuses, and writes nothing", func() {
			defs = defsWith(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			tip := l.Tip()

			err := task.Claim(l, folded(l), g, defs, "V1", "alice")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("claim:blocked:V2")))
			Expect(l.Tip()).To(Equal(tip), "the branch moved")
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusDraft))
		})

		It("lets exactly one of two claims decided from one read land", func() {
			// The gate is evaluated at a tip and the append is made at that
			// tip, so the compare-and-swap is the mutual exclusion between
			// the agents rather than a patch over it.
			d := folded(l)
			Expect(task.Claim(l, d, g, defs, "V1", "alice")).To(Succeed())
			landed := plumb(repo, "", "rev-parse", ref)
			objects := plumb(repo, "", "count-objects")

			err := task.Claim(l, d, g, defs, "V1", "bob")
			Expect(err).To(MatchError(task.ErrLostRace))
			Expect(plumb(repo, "", "rev-parse", ref)).To(Equal(landed), "the branch moved")
			Expect(plumb(repo, "", "count-objects")).To(Equal(objects), "an object was written")
			Expect(stateOf(l, "V1").Claimant).To(Equal("alice"))
		})

		It("refuses a call that names no task and one that names no actor", func() {
			d := folded(l)

			Expect(task.Claim(l, d, g, defs, "", "alice")).To(MatchError(ContainSubstring("task")))
			Expect(task.Claim(l, d, g, defs, "V1", " ")).To(MatchError(ContainSubstring("actor")))
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusDraft))
		})

		It("passes a refusal an unlapsed force already covers", func() {
			defs = defsWith(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			Expect(task.Force(l, folded(l), g, defs, "V1", "the owner",
				"V2 is a documentation task nobody is doing this week", "claim:blocked:V2")).To(Succeed())

			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusInProgress))
		})

		It("still refuses the refusals a force did not name", func() {
			defs = defsWith(map[string][]task.Blocker{
				"V1": {claim("V2", task.ReleaseDone), claim("V3", task.ReleaseDone)},
				"V2": nil,
				"V3": nil,
			})
			g, _ = graphOf(defs)
			register(l, "V3")
			Expect(task.Force(l, folded(l), g, defs, "V1", "the owner",
				"V2 is a documentation task nobody is doing this week", "claim:blocked:V2")).To(Succeed())

			err := task.Claim(l, folded(l), g, defs, "V1", "alice")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("claim:blocked:V3")))
			Expect(err).NotTo(MatchError(ContainSubstring("claim:blocked:V2")))
		})
	})

	Describe("Unclaim", func() {
		BeforeEach(func() {
			register(l, "V1", "V2")
		})

		It("gives up the claim, so the task is startable again with no force", func() {
			// An implementer dying mid-task is routine, and a force is the
			// one thing that must not become the ordinary route past it.
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())

			Expect(task.Unclaim(l, folded(l), "V1", "the owner", "the implementer died mid-task")).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			last := events[len(events)-1]
			Expect(last.Kind).To(Equal(task.Retracted), "Released records a blocker opening, not a freed claim")
			Expect(last.Reason).To(Equal("the implementer died mid-task"))
			Expect(stateOf(l, "V1")).To(Equal(task.State{Status: task.StatusReady}))

			Expect(task.Claim(l, folded(l), g, defs, "V1", "bob")).To(Succeed())
			Expect(stateOf(l, "V1").Claimant).To(Equal("bob"))
		})

		DescribeTable("refuses a task that holds no claim to give up",
			func(prepare func(l *task.Log), want task.Status) {
				prepare(l)
				tip := l.Tip()

				err := task.Unclaim(l, folded(l), "V1", "the owner", "a release nobody should have run")
				Expect(err).To(MatchError(task.ErrRefused))
				Expect(l.Tip()).To(Equal(tip), "the branch moved")
				Expect(stateOf(l, "V1").Status).To(Equal(want))
			},
			Entry("a draft nobody has claimed", func(_ *task.Log) {}, task.StatusDraft),
			Entry("a merged task awaiting acceptance", func(l *task.Log) {
				Expect(l.AppendAt(l.Tip(), task.Event{Task: "V1", Kind: task.Shipped, Actor: "ci"})).To(Succeed())
			}, task.StatusShipped),
			// A Retracted event on an accepted task withdraws the
			// acceptance, which is a different act with its own verb. A
			// release that met one would quietly un-accept the task.
			Entry("an accepted task, which this verb must not un-accept", func(l *task.Log) {
				Expect(l.AppendAt(l.Tip(), task.Event{Task: "V1", Kind: task.Done, Actor: "the owner"})).To(Succeed())
			}, task.StatusDone),
		)

		It("refuses a release that records no reason", func() {
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())
			tip := l.Tip()

			Expect(task.Unclaim(l, folded(l), "V1", "the owner", " ")).To(MatchError(ContainSubstring("reason")))
			Expect(l.Tip()).To(Equal(tip))
		})

		It("refuses a release that names no actor", func() {
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())

			Expect(task.Unclaim(l, folded(l), "V1", "", "the implementer died mid-task")).
				To(MatchError(ContainSubstring("actor")))
		})
	})

	Describe("Force", func() {
		BeforeEach(func() {
			defs = defsWith(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			register(l, "V1", "V2")
		})

		It("records the override, its reason and the refusal it overrides", func() {
			Expect(task.Force(l, folded(l), g, defs, "V1", "the owner",
				"V2 is a documentation task nobody is doing this week", "claim:blocked:V2")).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			last := events[len(events)-1]
			Expect(last.Kind).To(Equal(task.Forced))
			Expect(last.Overrides).To(Equal("claim:blocked:V2"))
			Expect(last.Reason).To(Equal("V2 is a documentation task nobody is doing this week"))
			Expect(stateOf(l, "V1")).To(Equal(task.State{
				Status:     task.StatusDraft,
				Forced:     true,
				ForcedOver: []string{"claim:blocked:V2"},
			}))
		})

		It("refuses a refusal the gate did not raise in this call, and says what it did raise", func() {
			// A force citing a refusal that never held could never stop
			// holding either, so it would be an override that never lapses.
			tip := l.Tip()

			err := task.Force(l, folded(l), g, defs, "V1", "the owner",
				"the criteria are in the plan", "claim:criteria")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("claim:criteria")))
			Expect(err).To(MatchError(ContainSubstring("claim:blocked:V2")))
			Expect(l.Tip()).To(Equal(tip), "the branch moved")
			Expect(stateOf(l, "V1").Forced).To(BeFalse())
		})

		It("refuses a force on a task the gate does not refuse at all", func() {
			err := task.Force(l, folded(l), g, defs, "V2", "the owner",
				"it felt faster", "claim:blocked:V1")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(stateOf(l, "V2").Forced).To(BeFalse())
		})

		It("refuses a force that records no reason and one that names no refusal", func() {
			d := folded(l)

			Expect(task.Force(l, d, g, defs, "V1", "the owner", " ", "claim:blocked:V2")).
				To(MatchError(ContainSubstring("reason")))
			Expect(task.Force(l, d, g, defs, "V1", "the owner", "V2 is not moving", " ")).
				To(MatchError(ContainSubstring("refusal")))
			Expect(stateOf(l, "V1").Forced).To(BeFalse())
		})

		It("keeps every override, so a second force cannot erase the first", func() {
			defs = bareDefs(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)

			Expect(task.Force(l, folded(l), g, defs, "V1", "the owner",
				"V2 is a documentation task nobody is doing this week", "claim:blocked:V2")).To(Succeed())
			Expect(task.Force(l, folded(l), g, defs, "V1", "the owner",
				"the obligations are the plan's and the plan is merged", "claim:criteria")).To(Succeed())

			Expect(stateOf(l, "V1").ForcedOver).To(Equal([]string{"claim:blocked:V2", "claim:criteria"}))
		})
	})

	Describe("Unlapsed", func() {
		BeforeEach(func() {
			defs = defsWith(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			register(l, "V1", "V2")
			Expect(task.Force(l, folded(l), g, defs, "V1", "the owner",
				"V2 is a documentation task nobody is doing this week", "claim:blocked:V2")).To(Succeed())
		})

		It("reports an override whose refusal still holds", func() {
			Expect(task.Unlapsed(g, defs, folded(l).States(), "V1")).To(ConsistOf("claim:blocked:V2"))
		})

		It("stops reporting it once the refusal no longer holds", func() {
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "V2", Kind: task.Done, Actor: "the owner"})).To(Succeed())

			Expect(task.Unlapsed(g, defs, folded(l).States(), "V1")).To(BeEmpty())
		})

		It("leaves the record that the task's state rested on an override", func() {
			// An exception that disappears on the next ordinary event is an
			// exception nobody can audit, so lapsing silences the finding
			// and never the fact.
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "V2", Kind: task.Done, Actor: "the owner"})).To(Succeed())

			Expect(stateOf(l, "V1").Forced).To(BeTrue())
			Expect(stateOf(l, "V1").ForcedOver).To(ConsistOf("claim:blocked:V2"))
		})

		It("reports nothing for a task no force names", func() {
			Expect(task.Unlapsed(g, defs, folded(l).States(), "V2")).To(BeEmpty())
		})

		It("stops reporting an overridden claim once another actor holds it", func() {
			// The claimant is part of the refusal's name, so an override of
			// one agent's claim is not an override of the next one's.
			Expect(task.Claim(l, folded(l), g, defs, "V2", "alice")).To(Succeed())
			Expect(task.Force(l, folded(l), g, defs, "V2", "the owner",
				"alice's session died and the claim is stale", "claim:claimed:alice")).To(Succeed())
			Expect(task.Unlapsed(g, defs, folded(l).States(), "V2")).To(ConsistOf("claim:claimed:alice"))

			Expect(task.Claim(l, folded(l), g, defs, "V2", "bob")).To(Succeed())

			Expect(task.Unlapsed(g, defs, folded(l).States(), "V2")).To(BeEmpty())
			Expect(refusalNames(task.ClaimRefusals(g, defs, folded(l).States(), "V2"))).
				To(ConsistOf("claim:claimed:bob"))
		})
	})

	Describe("FoldLog", func() {
		It("is the log's tip and the state its events folded to", func() {
			register(l, "V1")

			d := folded(l)
			Expect(d.Tip()).To(Equal(plumb(repo, "", "rev-parse", ref)))
			Expect(d.States()).To(HaveKeyWithValue("V1", task.State{Status: task.StatusDraft}))
		})

		It("refuses a log that is not whole, so no gate decides against a board with events missing", func() {
			register(l, "V1")
			handCommit(repo, ref, map[string]string{"notes.txt": "a note somebody left\n"})

			_, err := task.FoldLog(l)
			Expect(err).To(MatchError(ContainSubstring("notes.txt")))
		})
	})
})
