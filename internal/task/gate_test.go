package task_test

import (
	"slices"
	"strings"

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

// refusalNamed is the one refusal that goes by a name, so a spec can read its
// sentence without depending on the position it came back in.
func refusalNamed(refusals []task.Refusal, name string) task.Refusal {
	GinkgoHelper()
	for _, r := range refusals {
		if r.Name() == name {
			return r
		}
	}
	Fail("no refusal named " + name + " among " + strings.Join(refusalNames(refusals), ", "))
	return task.Refusal{}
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

		It("refuses a claim on a task the log never registered, naming it", func() {
			// The fold keeps the status of a {never registered, claimed}
			// pair, so without this the event would land and the task would
			// still read untouched: state that exists and is never reported,
			// which is the silent loss this design refuses everywhere else.
			refusals := task.ClaimRefusals(g, defs, folded(l).States(), "V1")
			Expect(refusalNames(refusals)).To(ConsistOf("claim:unregistered"))
			Expect(refusals[0].Msg).To(ContainSubstring("V1"))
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

		It("refuses a prerequisite no definition declares by its own name, and says the id is undeclared", func() {
			// A dependency must name a task that is defined, and anything
			// else is an error (owner, 2026-12-14). Reported as
			// claim:blocked:BC-99 it sent its reader to look up the progress
			// of a task that does not exist; such an edge never opens at all.
			defs = defsWith(map[string][]task.Blocker{"V1": {claim("BC-99", task.ReleaseDone)}})
			g, _ = graphOf(defs)
			register(l, "V1")

			refusals := task.ClaimRefusals(g, defs, folded(l).States(), "V1")
			Expect(refusalNames(refusals)).To(ConsistOf("claim:undeclared:BC-99"))
			Expect(refusals[0].Subject).To(Equal("BC-99"))
			Expect(refusals[0].Msg).To(ContainSubstring("no definition declares"))
		})

		It("tells a dangling edge apart from a declaration nobody could read", func() {
			// The two call for different work and must not share a refusal:
			// one is a line to correct, naming the id that is missing, and
			// the other is a line nobody has parsed at all.
			dangling := defsWith(map[string][]task.Blocker{"V1": {claim("BC-99", task.ReleaseDone)}})
			dg, _ := graphOf(dangling)
			unread := defsWith(map[string][]task.Blocker{"V1": nil})
			ug, _ := graphOf(unread, task.Finding{Kind: task.FindingUnparsed, Task: "V1", Loc: "plans/V.md:7"})
			register(l, "V1")
			st := folded(l).States()

			Expect(refusalNames(task.ClaimRefusals(dg, dangling, st, "V1"))).
				To(ConsistOf("claim:undeclared:BC-99"))
			Expect(dg.Incomplete("V1")).To(BeFalse())
			Expect(refusalNames(task.ClaimRefusals(ug, unread, st, "V1"))).
				To(ConsistOf("claim:incomplete"))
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

		It("pins the obligations the claim was made against, in the shape a close pins", func() {
			// The two pins are the whole mechanism behind "the list that binds
			// is the one the claim saw": pinned to incomparable shapes, the
			// rule had nothing to check (owner, 2026-12-11).
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events[len(events)-1].DefHash).To(Equal(task.CriteriaPin("V1", defs["V1"].Criteria)))
		})

		It("does not pin the whole definition, which a rewritten dependency line moves", func() {
			// Comparing the pins against the definition hash would report drift
			// on every plan edit, which is the noisy report the design rejects.
			rewritten := defsWith(map[string][]task.Blocker{
				"V1": {onClose("V2", task.ReleaseMerged)},
				"V2": nil,
			})
			rewrittenGraph, _ := graphOf(rewritten)

			Expect(task.Claim(l, folded(l), rewrittenGraph, rewritten, "V1", "alice")).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			last := events[len(events)-1]
			Expect(last.DefHash).NotTo(Equal(rewritten["V1"].Hash()))
			Expect(last.DefHash).To(Equal(task.CriteriaPin("V1", defs["V1"].Criteria)),
				"the obligations did not change, so neither did the pin")
		})

		It("refuses a task the log never registered, and writes nothing", func() {
			defs = defsWith(map[string][]task.Blocker{"V1": nil, "V2": nil, "V3": nil})
			g, _ = graphOf(defs)
			tip := l.Tip()

			err := task.Claim(l, folded(l), g, defs, "V3", "alice")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("claim:unregistered")))
			Expect(l.Tip()).To(Equal(tip), "the branch moved")
			Expect(folded(l).States()).NotTo(HaveKey("V3"))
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
			Expect(task.Force(l, folded(l), g, defs, task.OpClaim, "V1", "the owner",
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
			Expect(task.Force(l, folded(l), g, defs, task.OpClaim, "V1", "the owner",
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
			Expect(task.Force(l, folded(l), g, defs, task.OpClaim, "V1", "the owner",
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

			err := task.Force(l, folded(l), g, defs, task.OpClaim, "V1", "the owner",
				"the criteria are in the plan", "claim:criteria")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("claim:criteria")))
			Expect(err).To(MatchError(ContainSubstring("claim:blocked:V2")))
			Expect(l.Tip()).To(Equal(tip), "the branch moved")
			Expect(stateOf(l, "V1").Forced).To(BeFalse())
		})

		It("refuses a force on a task the gate does not refuse at all", func() {
			err := task.Force(l, folded(l), g, defs, task.OpClaim, "V2", "the owner",
				"it felt faster", "claim:blocked:V1")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(stateOf(l, "V2").Forced).To(BeFalse())
		})

		It("refuses a force that records no reason and one that names no refusal", func() {
			d := folded(l)

			Expect(task.Force(l, d, g, defs, task.OpClaim, "V1", "the owner", " ", "claim:blocked:V2")).
				To(MatchError(ContainSubstring("reason")))
			Expect(task.Force(l, d, g, defs, task.OpClaim, "V1", "the owner", "V2 is not moving", " ")).
				To(MatchError(ContainSubstring("refusal")))
			Expect(stateOf(l, "V1").Forced).To(BeFalse())
		})

		It("names the gate, so one gate's refusal cannot be forced through the other", func() {
			// Here the claim gate raises claim:blocked:V2 and the close gate
			// raises close:unclaimed, and neither name satisfies the other.
			err := task.Force(l, folded(l), g, defs, task.OpClose, "V1", "the owner",
				"V2 is a documentation task nobody is doing this week", "claim:blocked:V2")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("the close gate did not raise")))
			Expect(err).To(MatchError(ContainSubstring("close:unclaimed")))

			err = task.Force(l, folded(l), g, defs, task.OpClaim, "V1", "the owner",
				"nobody is going to accept it either", "close:unclaimed")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("the claim gate did not raise")))
			Expect(stateOf(l, "V1").Forced).To(BeFalse())
		})

		It("refuses a gate this binary does not have, as a usage error rather than a refusal", func() {
			err := task.Force(l, folded(l), g, defs, task.GateOp("accept"), "V1", "the owner",
				"it felt faster", "accept:blocked:V2")
			Expect(err).To(MatchError(ContainSubstring("accept")))
			Expect(err).NotTo(MatchError(task.ErrRefused))
			Expect(stateOf(l, "V1").Forced).To(BeFalse())
		})

		It("keeps every override, so a second force cannot erase the first", func() {
			defs = bareDefs(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)

			Expect(task.Force(l, folded(l), g, defs, task.OpClaim, "V1", "the owner",
				"V2 is a documentation task nobody is doing this week", "claim:blocked:V2")).To(Succeed())
			Expect(task.Force(l, folded(l), g, defs, task.OpClaim, "V1", "the owner",
				"the obligations are the plan's and the plan is merged", "claim:criteria")).To(Succeed())

			Expect(stateOf(l, "V1").ForcedOver).To(Equal([]string{"claim:blocked:V2", "claim:criteria"}))
		})
	})

	Describe("Unlapsed", func() {
		BeforeEach(func() {
			defs = defsWith(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			register(l, "V1", "V2")
			Expect(task.Force(l, folded(l), g, defs, task.OpClaim, "V1", "the owner",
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

		It("reports a close override while the close gate raises it, and stops once it lapses", func() {
			// Asking the claim gate alone would report every close override
			// as lapsed from the moment it was written, which is an override
			// disappearing without its refusal having stopped holding.
			Expect(task.Force(l, folded(l), g, defs, task.OpClose, "V2", "the owner",
				"nobody has started V2 and the release is cut tomorrow", "close:unclaimed")).To(Succeed())
			Expect(task.Unlapsed(g, defs, folded(l).States(), "V2")).To(ConsistOf("close:unclaimed"))

			Expect(task.Claim(l, folded(l), g, defs, "V2", "alice")).To(Succeed())

			Expect(task.Unlapsed(g, defs, folded(l).States(), "V2")).To(BeEmpty())
		})

		It("reports nothing for a task no force names", func() {
			Expect(task.Unlapsed(g, defs, folded(l).States(), "V2")).To(BeEmpty())
		})

		It("lets a claim past a dangling edge when a force names it, and lapses once the id is declared", func() {
			// The hatch the owner required for a dangling edge is the one
			// pitmaster already has, and nothing about it is special: the
			// force names claim:undeclared:BC-99, the claim finds it covered,
			// and the override stops being reported the moment a definition
			// declares BC-99 -- at which point the ordinary blocked refusal
			// takes over, uncovered, because an override names one refusal
			// and no other.
			dangling := defsWith(map[string][]task.Blocker{"V1": {claim("BC-99", task.ReleaseDone)}})
			dg, _ := graphOf(dangling)
			Expect(task.Force(l, folded(l), dg, dangling, task.OpClaim, "V1", "the owner",
				"BC-99 is the review's own number and the plan heading lands with the fix",
				"claim:undeclared:BC-99")).To(Succeed())
			Expect(task.Unlapsed(dg, dangling, folded(l).States(), "V1")).
				To(ContainElement("claim:undeclared:BC-99"))

			Expect(task.Claim(l, folded(l), dg, dangling, "V1", "alice")).To(Succeed())

			declared := defsWith(map[string][]task.Blocker{
				"V1":    {claim("BC-99", task.ReleaseDone)},
				"BC-99": nil,
			})
			ng, _ := graphOf(declared)
			Expect(task.Unlapsed(ng, declared, folded(l).States(), "V1")).
				NotTo(ContainElement("claim:undeclared:BC-99"))
			Expect(refusalNames(task.ClaimRefusals(ng, declared, folded(l).States(), "V1"))).
				To(ContainElement("claim:blocked:BC-99"))
		})

		It("stops reporting an overridden claim once another actor holds it", func() {
			// The claimant is part of the refusal's name, so an override of
			// one agent's claim is not an override of the next one's.
			Expect(task.Claim(l, folded(l), g, defs, "V2", "alice")).To(Succeed())
			Expect(task.Force(l, folded(l), g, defs, task.OpClaim, "V2", "the owner",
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

// closeTree stands in for the output of git rev-parse HEAD^{tree}, which is
// what a result's tree is read from. Nothing verifies it: it is provenance
// for a reader, and it is not the tree the pull request eventually lands,
// which is unknowable before merge and changes under a rebase.
const closeTree = "9b4d4c1f0e1c4a5b8d0f2a3c4e5f607182939495"

// closeDefs indexes definitions carrying the two kinds of criterion the close
// gate tells apart: one a command settles and one an attestation does. Every
// close spec needs both, because the rules that differ between them -- a tree
// for a command, a non-empty attestation for prose -- are half the gate.
func closeDefs(blockers map[string][]task.Blocker) map[string]task.Def {
	defs := make(map[string]task.Def, len(blockers))
	for id, bs := range blockers {
		defs[id] = task.Def{ID: id, Blockers: bs, Criteria: closeCriteria()}
	}
	return defs
}

// closeCriteria is that pair of criteria, built per call so that a spec which
// rewords one cannot reach another spec through a shared slice.
func closeCriteria() []task.Criterion {
	return []task.Criterion{
		{Text: "make check is green", Command: []string{"make", "check"}},
		{Text: "the record reads honestly to somebody who was not here"},
	}
}

// passing is evidence that answers both of those criteria: a recorded run for
// the first and an attestation for the second. The tool did not produce it --
// it records a result it is given -- so a spec builds it the way a closer
// hands it over.
func passing() []task.Result {
	return []task.Result{
		{Criterion: 0, Command: []string{"make", "check"}, Tail: "ok\n", Tree: closeTree},
		{Criterion: 1, Attested: "I read the log back and it says what happened"},
	}
}

// pinOf is the pin the last event of a kind carries. A claim's and a close's
// are compared through it, which is the comparison "the list that binds is
// the one the claim saw" rests on and the one Task 10 will make.
func pinOf(events []task.Event, kind task.EventKind) string {
	GinkgoHelper()
	for _, e := range slices.Backward(events) {
		if e.Kind == kind {
			return e.DefHash
		}
	}
	Fail("the log holds no " + string(kind) + " event")
	return ""
}

var _ = Describe("the close gate", func() {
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
		defs = closeDefs(map[string][]task.Blocker{"V1": nil, "V2": nil})
		g, _ = graphOf(defs)
		register(l, "V1", "V2")
	})

	Describe("CloseRefusals", func() {
		It("raises nothing for a claimed task whose acceptance nothing holds", func() {
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())

			Expect(task.CloseRefusals(g, defs, folded(l).States(), "V1")).To(BeEmpty())
		})

		DescribeTable("refuses a task that holds no claim to close against",
			func(prepare func(l *task.Log)) {
				prepare(l)

				Expect(refusalNames(task.CloseRefusals(g, defs, folded(l).States(), "V1"))).
					To(ConsistOf("close:unclaimed"))
			},
			Entry("a draft nobody has claimed", func(_ *task.Log) {}),
			Entry("a merged task awaiting acceptance", func(l *task.Log) {
				Expect(l.AppendAt(l.Tip(), task.Event{Task: "V1", Kind: task.Shipped, Actor: "ci"})).To(Succeed())
			}),
			Entry("a task whose claim was given up mid-way", func(l *task.Log) {
				Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())
				Expect(task.Unclaim(l, folded(l), "V1", "the owner", "the implementer died mid-task")).To(Succeed())
			}),
			Entry("a task already accepted, which has no second acceptance to make", func(l *task.Log) {
				Expect(l.AppendAt(l.Tip(), task.Event{Task: "V1", Kind: task.Done, Actor: "the owner"})).To(Succeed())
			}),
		)

		It("refuses a close behind a prerequisite no definition declares, by its own name", func() {
			// The close gate names it for the claim gate's reason: an edge to
			// an id nothing declares never opens, so saying the prerequisite
			// has not reached its release would be a report about a task that
			// does not exist.
			dangling := defsWith(map[string][]task.Blocker{
				"V1": {{Task: "BC-99", On: task.OpClose, Rel: task.ReleaseDone}},
			})
			dg, _ := graphOf(dangling)
			register(l, "V1")
			Expect(task.Claim(l, folded(l), dg, dangling, "V1", "alice")).To(Succeed())

			refusals := task.CloseRefusals(dg, dangling, folded(l).States(), "V1")
			Expect(refusalNames(refusals)).To(ConsistOf("close:undeclared:BC-99"))
			Expect(refusals[0].Msg).To(ContainSubstring("no definition declares"))
		})

		It("refuses a task the log never registered, which holds no claim either", func() {
			refusals := task.CloseRefusals(g, defs, folded(l).States(), "GONE")
			Expect(refusalNames(refusals)).To(ConsistOf("close:unclaimed", "close:criteria"))
			Expect(refusalNamed(refusals, "close:unclaimed").Msg).To(ContainSubstring("never registered"))
		})

		It("refuses a task whose criteria list is empty, naming it", func() {
			// With no criteria the evidence rules have nothing to bite on, so a
			// close here is a close by no results at all. The claim gate
			// refuses the same emptiness, and this is a separate refusal rather
			// than a consequence of that one: one force must not open two
			// gates (owner, 2026-12-11).
			bare := bareDefs(map[string][]task.Blocker{"V1": nil})
			bareGraph, _ := graphOf(bare)
			Expect(task.Force(l, folded(l), bareGraph, bare, task.OpClaim, "V1", "the owner",
				"the obligations are the plan's and the plan is merged", "claim:criteria")).To(Succeed())
			Expect(task.Claim(l, folded(l), bareGraph, bare, "V1", "alice")).To(Succeed())

			refusals := task.CloseRefusals(bareGraph, bare, folded(l).States(), "V1")
			Expect(refusalNames(refusals)).To(ConsistOf("close:criteria"))
			Expect(refusals[0].Msg).To(ContainSubstring("V1"))
		})

		It("refuses a task no definition declares under the same refusal", func() {
			// The claim gate answers both emptinesses with one name so that one
			// force covers whichever shape it is; the close gate does the same.
			register(l, "GONE")
			Expect(task.Force(l, folded(l), g, defs, task.OpClaim, "GONE", "the owner",
				"the plan heading was renamed while the task was in progress", "claim:criteria")).To(Succeed())
			Expect(task.Claim(l, folded(l), g, defs, "GONE", "alice")).To(Succeed())

			refusals := task.CloseRefusals(g, defs, folded(l).States(), "GONE")
			Expect(refusalNames(refusals)).To(ConsistOf("close:criteria"))
			Expect(refusals[0].Msg).To(ContainSubstring("no definition"))
		})

		It("refuses an unresolved acceptance blocker, naming it", func() {
			defs = closeDefs(map[string][]task.Blocker{"V1": {onClose("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())

			refusals := task.CloseRefusals(g, defs, folded(l).States(), "V1")
			Expect(refusalNames(refusals)).To(ConsistOf("close:blocked:V2"))
			Expect(refusals[0].Subject).To(Equal("V2"))
		})

		It("ignores a claim blocker, which holds the start and not the acceptance", func() {
			defs = closeDefs(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			Expect(task.Force(l, folded(l), g, defs, task.OpClaim, "V1", "the owner",
				"V2 is a documentation task nobody is doing this week", "claim:blocked:V2")).To(Succeed())
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())

			Expect(task.CloseRefusals(g, defs, folded(l).States(), "V1")).To(BeEmpty())
		})

		It("refuses a task whose declaration was not read in full", func() {
			// A flagged declaration yields no blockers at all, so the task
			// reads as held by nothing. The close gate fails safe for the
			// claim gate's reason: the alternative is accepting a task an
			// edge nobody read was holding.
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())
			g, _ = graphOf(defs, task.Finding{Kind: task.FindingFlagged, Task: "V1", Loc: "plans/V.md:7"})

			refusals := task.CloseRefusals(g, defs, folded(l).States(), "V1")
			Expect(refusalNames(refusals)).To(ConsistOf("close:incomplete"))
			Expect(refusals[0].Msg).To(ContainSubstring("V1"))
		})
	})

	Describe("Close", func() {
		BeforeEach(func() {
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())
		})

		It("records the acceptance, its evidence and the criteria it pins, at the tip it decided against", func() {
			d := folded(l)

			Expect(task.Close(l, d, g, defs, "V1", task.Closing{Closer: "alice", Results: passing()})).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			last := events[len(events)-1]
			Expect(last.Kind).To(Equal(task.Done))
			Expect(last.Task).To(Equal("V1"))
			Expect(last.Actor).To(Equal("alice"))
			Expect(last.Parent).To(Equal(d.Tip()))
			Expect(last.Evidence).To(Equal(passing()))
			Expect(last.Reason).To(BeEmpty(), "nothing differed, so nothing is reported")
			Expect(last.DefHash).To(Equal(task.CriteriaPin("V1", closeCriteria())))
			Expect(stateOf(l, "V1")).To(Equal(task.State{
				Status:   task.StatusDone,
				Claimant: "alice",
				DefHash:  task.CriteriaPin("V1", closeCriteria()),
			}))
		})

		It("accepts a task that merged nothing: no shipment and no pull request anywhere", func() {
			// The owner's ruling of 2026-12-14: a task must be completable
			// with no pull request at all. Reconfiguring a repository's
			// settings and changing a kernel's command line are his examples,
			// and they merge nothing. The log here holds a registration and a
			// claim and no Shipped event, and no gate reads the forge, a merge
			// commit or a shipment -- CloseRefusals asks only what the board
			// says and closingRefusals only what the evidence covers.
			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			for _, e := range events {
				Expect(e.Kind).NotTo(Equal(task.Shipped), "nothing has merged for this task")
			}

			Expect(task.CloseRefusals(g, defs, folded(l).States(), "V1")).To(BeEmpty(),
				"the board holds nothing against a close that merged nothing")
			Expect(task.Close(l, folded(l), g, defs, "V1", task.Closing{
				Closer: "alice",
				Results: []task.Result{
					{Criterion: 0, Command: []string{"make", "check"}, Tail: "ok\n", Tree: closeTree},
					{Criterion: 1, Attested: "the repository's settings now read as the criterion asks"},
				},
			})).To(Succeed())
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusDone))
		})

		It("accepts the controller, which is the only sanctioned handoff", func() {
			// The implementer may not push, so the implementer claims and the
			// controller ships and closes. A gate refusing every closer but
			// the claimant would make that handoff illegal.
			Expect(task.Close(l, folded(l), g, defs, "V1", task.Closing{
				Closer: "the controller", Controller: "the controller", Results: passing(),
			})).To(Succeed())

			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusDone))
			Expect(stateOf(l, "V1").Claimant).To(Equal("alice"), "the claim is who did the work")
		})

		It("refuses a close by neither the claimant nor the controller, naming the closer", func() {
			tip := l.Tip()

			err := task.Close(l, folded(l), g, defs, "V1", task.Closing{
				Closer: "carol", Controller: "the controller", Results: passing(),
			})
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("close:closer:carol")))
			Expect(l.Tip()).To(Equal(tip), "the branch moved")
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusInProgress))
		})

		It("refuses a close where no controller is named and the closer is not the claimant", func() {
			err := task.Close(l, folded(l), g, defs, "V1", task.Closing{Closer: "bob", Results: passing()})
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("close:closer:bob")))
		})

		It("refuses a draft with no criteria, which no results would otherwise satisfy", func() {
			// This is the whole reason the close is anchored to a claim: with
			// no claim required, a task nobody wrote obligations for is
			// closable by nobody having checked anything.
			bare := bareDefs(map[string][]task.Blocker{"V3": nil})
			bareGraph, _ := graphOf(bare)
			register(l, "V3")

			err := task.Close(l, folded(l), bareGraph, bare, "V3", task.Closing{Closer: "alice"})
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("close:unclaimed")))
			Expect(err).To(MatchError(ContainSubstring("close:criteria")))
			Expect(stateOf(l, "V3").Status).To(Equal(task.StatusDraft))
		})

		It("is not opened by the force that got the task claimed, which is the hole this closes", func() {
			// A task claimed over a forced claim:criteria was closable with no
			// results at all: with no criteria there is nothing for the
			// evidence rules to check, so one force at claim time reached past
			// the whole close gate. Eight rounds of review settled on every
			// bypass being named and recorded, and one that an unrelated force
			// opens silently is the shape they rejected (owner, 2026-12-11).
			bare := bareDefs(map[string][]task.Blocker{"V3": nil})
			bareGraph, _ := graphOf(bare)
			register(l, "V3")
			Expect(task.Force(l, folded(l), bareGraph, bare, task.OpClaim, "V3", "the owner",
				"the obligations are the plan's and the plan is merged", "claim:criteria")).To(Succeed())
			Expect(task.Claim(l, folded(l), bareGraph, bare, "V3", "alice")).To(Succeed())
			tip := l.Tip()

			err := task.Close(l, folded(l), bareGraph, bare, "V3", task.Closing{Closer: "alice"})
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("close:criteria")))
			Expect(l.Tip()).To(Equal(tip), "the branch moved")
			Expect(stateOf(l, "V3").Status).To(Equal(task.StatusInProgress))
		})

		It("accepts a criteria-less close over a force of its own, which never lapses", func() {
			// The hatch is narrower, not shut: a task whose plan heading was
			// renamed mid-way would otherwise be unclosable for ever, and a
			// gate with no hatch gets routed around outside the tool. What it
			// costs is a second override, named and recorded -- and one that
			// goes on being reported, because the refusal it names cannot stop
			// holding while the criteria are still missing.
			bare := bareDefs(map[string][]task.Blocker{"V3": nil})
			bareGraph, _ := graphOf(bare)
			register(l, "V3")
			Expect(task.Force(l, folded(l), bareGraph, bare, task.OpClaim, "V3", "the owner",
				"the obligations are the plan's and the plan is merged", "claim:criteria")).To(Succeed())
			Expect(task.Claim(l, folded(l), bareGraph, bare, "V3", "alice")).To(Succeed())
			Expect(task.Force(l, folded(l), bareGraph, bare, task.OpClose, "V3", "the owner",
				"the plan carries the obligations and the work is finished", "close:criteria")).To(Succeed())

			Expect(task.Close(l, folded(l), bareGraph, bare, "V3", task.Closing{Closer: "alice"})).To(Succeed())

			Expect(stateOf(l, "V3").Status).To(Equal(task.StatusDone))
			Expect(task.Unlapsed(bareGraph, bare, folded(l).States(), "V3")).
				To(ContainElement("close:criteria"))
		})

		It("refuses fewer results than criteria, naming the uncovered ones", func() {
			err := task.Close(l, folded(l), g, defs, "V1",
				task.Closing{Closer: "alice", Results: passing()[:1]})
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("close:uncovered:1")))
			Expect(err).To(MatchError(ContainSubstring("the record reads honestly to somebody who was not here")))
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusInProgress))
		})

		It("refuses two results for one criterion and none for the other, which a count check admits", func() {
			twice := []task.Result{passing()[0], passing()[0]}

			err := task.Close(l, folded(l), g, defs, "V1", task.Closing{Closer: "alice", Results: twice})
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("close:repeated:0")))
			Expect(err).To(MatchError(ContainSubstring("close:uncovered:1")))
		})

		It("refuses a result covering a criterion the list does not have", func() {
			stray := append(passing(), task.Result{Criterion: 7, Attested: "something nobody asked for"})

			err := task.Close(l, folded(l), g, defs, "V1", task.Closing{Closer: "alice", Results: stray})
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("close:stray:7")))
		})

		It("refuses a non-zero exit code, naming the criterion", func() {
			failed := passing()
			failed[0].ExitCode = 2

			err := task.Close(l, folded(l), g, defs, "V1", task.Closing{Closer: "alice", Results: failed})
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("close:failed:0")))
			Expect(err).To(MatchError(ContainSubstring("exit code 2")))
		})

		It("refuses a criterion no command settles whose result attests nothing", func() {
			silent := passing()
			silent[1].Attested = " "

			err := task.Close(l, folded(l), g, defs, "V1", task.Closing{Closer: "alice", Results: silent})
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("close:unattested:1")))
		})

		It("refuses a result naming a command and no tree", func() {
			untreed := passing()
			untreed[0].Tree = ""

			err := task.Close(l, folded(l), g, defs, "V1", task.Closing{Closer: "alice", Results: untreed})
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("close:notree:0")))
		})

		It("refuses an unresolved acceptance blocker and writes nothing", func() {
			defs = closeDefs(map[string][]task.Blocker{"V1": {onClose("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			tip := l.Tip()

			err := task.Close(l, folded(l), g, defs, "V1", task.Closing{Closer: "alice", Results: passing()})
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("close:blocked:V2")))
			Expect(l.Tip()).To(Equal(tip), "the branch moved")
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusInProgress))
		})

		It("lets exactly one of two closes decided from one read land", func() {
			d := folded(l)
			Expect(task.Close(l, d, g, defs, "V1", task.Closing{Closer: "alice", Results: passing()})).To(Succeed())
			landed := plumb(repo, "", "rev-parse", ref)
			objects := plumb(repo, "", "count-objects")

			err := task.Close(l, d, g, defs, "V1", task.Closing{Closer: "alice", Results: passing()})
			Expect(err).To(MatchError(task.ErrLostRace))
			Expect(plumb(repo, "", "rev-parse", ref)).To(Equal(landed), "the branch moved")
			Expect(plumb(repo, "", "count-objects")).To(Equal(objects), "an object was written")
		})

		It("refuses a call that names no task and one that names no actor", func() {
			d := folded(l)

			Expect(task.Close(l, d, g, defs, "", task.Closing{Closer: "alice", Results: passing()})).
				To(MatchError(ContainSubstring("task")))
			Expect(task.Close(l, d, g, defs, "V1", task.Closing{Closer: " ", Results: passing()})).
				To(MatchError(ContainSubstring("actor")))
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusInProgress))
		})

		It("passes a refusal an unlapsed close force already covers", func() {
			defs = closeDefs(map[string][]task.Blocker{"V1": {onClose("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			Expect(task.Force(l, folded(l), g, defs, task.OpClose, "V1", "the owner",
				"V2 is a documentation task nobody is doing this week", "close:blocked:V2")).To(Succeed())

			Expect(task.Close(l, folded(l), g, defs, "V1", task.Closing{Closer: "alice", Results: passing()})).
				To(Succeed())
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusDone))
		})

		It("records both texts where the criteria the close read differ, and does not refuse", func() {
			// No program can tell a reworded criterion from a weakened one,
			// so the difference goes on the record for a person to judge and
			// the gate neither refuses nor decides it. The log keeps it
			// because the other list lives on a branch that may be gone by
			// the time anybody asks.
			read := []task.Criterion{
				{Text: "make check is green", Command: []string{"make", "check"}},
				{Text: "the record reads honestly to a reviewer"},
			}

			Expect(task.Close(l, folded(l), g, defs, "V1",
				task.Closing{Closer: "alice", Criteria: read, Results: passing()})).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			last := events[len(events)-1]
			Expect(last.Reason).To(ContainSubstring("criterion 1"))
			Expect(last.Reason).To(ContainSubstring("the record reads honestly to somebody who was not here"))
			Expect(last.Reason).To(ContainSubstring("the record reads honestly to a reviewer"))
			Expect(last.DefHash).To(Equal(task.CriteriaPin("V1", closeCriteria())),
				"the list that binds is the definition's, not the one the close read")
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusDone))
		})

		It("pins the same shape the claim pinned, so a reader can compare the two", func() {
			// This is the mechanism behind "the list that binds is the one the
			// claim saw". Nothing here adjudicates the comparison: it is
			// Task 10's to report.
			Expect(task.Close(l, folded(l), g, defs, "V1",
				task.Closing{Closer: "alice", Results: passing()})).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(pinOf(events, task.Done)).To(Equal(pinOf(events, task.Claimed)))
		})

		It("pins something else where the obligations changed between the claim and the close", func() {
			// Which of the two lists is the better statement of the obligation
			// is not a question a program answers, so the pins differing is the
			// whole of what the tool says: the change is visible and nothing
			// adjudicates it.
			tightened := defs["V1"]
			tightened.Criteria = closeCriteria()
			tightened.Criteria[1].Text = "the record reads honestly to a reviewer who was not here"
			defs["V1"] = tightened

			Expect(task.Close(l, folded(l), g, defs, "V1",
				task.Closing{Closer: "alice", Results: passing()})).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(pinOf(events, task.Done)).NotTo(Equal(pinOf(events, task.Claimed)))
		})

		It("pins nothing for a task no definition declares", func() {
			// Claiming one takes a force, and so does closing it: the two
			// emptinesses are refused separately. Pinning the hash of an empty
			// list would record the judgment as though a definition had been
			// read and found to ask for nothing.
			register(l, "GONE")
			Expect(task.Force(l, folded(l), g, defs, task.OpClaim, "GONE", "the owner",
				"the plan heading was renamed while the task was in progress", "claim:criteria")).To(Succeed())
			Expect(task.Claim(l, folded(l), g, defs, "GONE", "alice")).To(Succeed())
			Expect(task.Force(l, folded(l), g, defs, task.OpClose, "GONE", "the owner",
				"the plan heading was renamed while the task was in progress", "close:criteria")).To(Succeed())

			Expect(task.Close(l, folded(l), g, defs, "GONE", task.Closing{Closer: "alice"})).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events[len(events)-1].DefHash).To(BeEmpty())
			Expect(stateOf(l, "GONE").DefHash).To(BeEmpty())
		})
	})

	Describe("CriteriaDrift", func() {
		It("reports nothing for two lists that say the same thing", func() {
			Expect(task.CriteriaDrift(closeCriteria(), closeCriteria())).To(BeEmpty())
		})

		It("reports nothing for a criterion that was only reflowed", func() {
			// Rewrapping a plan paragraph is not a change to an obligation,
			// and reporting it would train every reader to skip the report.
			reflowed := closeCriteria()
			reflowed[1].Text = "the record reads honestly\n   to somebody who was not here"

			Expect(task.CriteriaDrift(closeCriteria(), reflowed)).To(BeEmpty())
		})

		It("reports both texts for a reworded criterion, side by side", func() {
			reworded := closeCriteria()
			reworded[1].Text = "the record reads honestly to a reviewer"

			Expect(task.CriteriaDrift(closeCriteria(), reworded)).To(Equal([]task.CriteriaChange{{
				Criterion: 1,
				Binding:   "the record reads honestly to somebody who was not here",
				Closing:   "the record reads honestly to a reviewer",
			}}))
		})

		It("reports a changed command, which is a changed obligation the text hides", func() {
			retargeted := closeCriteria()
			retargeted[0].Command = []string{"make", "test"}

			Expect(task.CriteriaDrift(closeCriteria(), retargeted)).To(Equal([]task.CriteriaChange{{
				Criterion: 0,
				Binding:   "make check is green [make check]",
				Closing:   "make check is green [make test]",
			}}))
		})

		It("reports a criterion one list does not have at all", func() {
			Expect(task.CriteriaDrift(closeCriteria(), closeCriteria()[:1])).To(Equal([]task.CriteriaChange{{
				Criterion: 1,
				Binding:   "the record reads honestly to somebody who was not here",
				Closing:   "",
			}}))

			added := append(closeCriteria(), task.Criterion{Text: "and one more thing"})
			Expect(task.CriteriaDrift(closeCriteria(), added)).To(Equal([]task.CriteriaChange{{
				Criterion: 2,
				Binding:   "",
				Closing:   "and one more thing",
			}}))
		})

		It("reports nothing where the close recorded no list, which is no comparison rather than agreement", func() {
			Expect(task.CriteriaDrift(closeCriteria(), nil)).To(BeEmpty())
		})
	})

	Describe("CriteriaPin", func() {
		It("is not the definition's hash, and does not move when a dependency line does", func() {
			// Pinning the definition would refuse a close for exactly what
			// the design asks: criteria reviewed in the task's own pull
			// request change that hash between claim and close.
			def := defs["V1"]
			rewritten := def
			rewritten.Blockers = []task.Blocker{onClose("V2", task.ReleaseMerged)}

			Expect(task.CriteriaPin(def.ID, def.Criteria)).NotTo(Equal(def.Hash()))
			Expect(rewritten.Hash()).NotTo(Equal(def.Hash()))
			Expect(task.CriteriaPin(rewritten.ID, rewritten.Criteria)).
				To(Equal(task.CriteriaPin(def.ID, def.Criteria)))
		})

		It("ignores a reflowed criterion and not a reworded one", func() {
			reflowed := closeCriteria()
			reflowed[1].Text = "  the record reads honestly   to somebody who was not here  "
			reworded := closeCriteria()
			reworded[1].Text = "the record reads honestly to a reviewer"

			Expect(task.CriteriaPin("V1", reflowed)).To(Equal(task.CriteriaPin("V1", closeCriteria())))
			Expect(task.CriteriaPin("V1", reworded)).NotTo(Equal(task.CriteriaPin("V1", closeCriteria())))
		})

		It("pins a command's arguments exactly, since whitespace in an argument is part of it", func() {
			spaced := closeCriteria()
			spaced[0].Command = []string{"make", " check"}

			Expect(task.CriteriaPin("V1", spaced)).NotTo(Equal(task.CriteriaPin("V1", closeCriteria())))
		})

		It("tells two tasks with identical criteria apart, so a mix-up cannot pass unseen", func() {
			Expect(task.CriteriaPin("V1", closeCriteria())).NotTo(Equal(task.CriteriaPin("V2", closeCriteria())))
		})
	})
})

var _ = Describe("retraction", func() {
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
		defs = closeDefs(map[string][]task.Blocker{"V1": nil, "V2": nil})
		g, _ = graphOf(defs)
		register(l, "V1", "V2")
	})

	// accept takes a task all the way to accepted, which is the one state a
	// retraction has anything to withdraw.
	accept := func(id, actor string) {
		GinkgoHelper()
		Expect(task.Claim(l, folded(l), g, defs, id, actor)).To(Succeed())
		Expect(task.Close(l, folded(l), g, defs, id,
			task.Closing{Closer: actor, Results: passing()})).To(Succeed())
	}

	// retract withdraws a judgment and fails the spec if the gate refuses, for
	// the specs about what the retraction reports rather than about the gate.
	retract := func(id, reason string) task.Retraction {
		GinkgoHelper()
		report, err := task.Retract(l, folded(l), g, id, "the owner", reason)
		Expect(err).NotTo(HaveOccurred())
		return report
	}

	Describe("Retract", func() {
		It("withdraws the acceptance, folding the task back to the claim it was accepted from", func() {
			accept("V1", "alice")
			d := folded(l)

			report, err := task.Retract(l, d, g, "V1", "the owner",
				"the evidence was read against the wrong tree")
			Expect(err).NotTo(HaveOccurred())
			Expect(report.Task).To(Equal("V1"))
			Expect(report.Dependents).To(BeEmpty())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			last := events[len(events)-1]
			Expect(last.Kind).To(Equal(task.Retracted))
			Expect(last.Actor).To(Equal("the owner"))
			Expect(last.Reason).To(Equal("the evidence was read against the wrong tree"))
			Expect(last.Parent).To(Equal(d.Tip()))
			// The claim stands and the pin is gone: the judgment is what was
			// withdrawn, and a pin left behind would say a judgment nothing
			// records had been made against a definition.
			Expect(stateOf(l, "V1")).To(Equal(task.State{
				Status: task.StatusInProgress, Claimant: "alice",
			}))
		})

		It("leaves the claim standing, so the same claimant can accept it again", func() {
			accept("V1", "alice")
			retract("V1", "the evidence was read against the wrong tree")

			Expect(task.Close(l, folded(l), g, defs, "V1",
				task.Closing{Closer: "alice", Results: passing()})).To(Succeed())
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusDone))
		})

		It("folds a backfilled acceptance back to the draft it was registered as", func() {
			// A task closed before the log existed was never claimed, so there
			// is no claim for the withdrawal to return it to.
			Expect(l.AppendAt(l.Tip(), task.Event{
				Task: "V1", Kind: task.ClosedAtAdoption, Actor: "the owner",
			})).To(Succeed())

			retract("V1", "the backfill named the wrong task")

			Expect(stateOf(l, "V1")).To(Equal(task.State{Status: task.StatusDraft}))
		})

		DescribeTable("refuses a task that holds no acceptance to withdraw",
			func(prepare func(l *task.Log), want task.Status) {
				prepare(l)
				tip := l.Tip()

				report, err := task.Retract(l, folded(l), g, "V1", "the owner",
					"a retraction nobody should have run")
				Expect(err).To(MatchError(task.ErrRefused))
				Expect(report).To(Equal(task.Retraction{}), "a refused retraction reports nothing")
				Expect(l.Tip()).To(Equal(tip), "the branch moved")
				Expect(stateOf(l, "V1").Status).To(Equal(want))
			},
			Entry("a draft nobody has accepted", func(_ *task.Log) {}, task.StatusDraft),
			Entry("a merged task awaiting acceptance", func(l *task.Log) {
				Expect(l.AppendAt(l.Tip(), task.Event{Task: "V1", Kind: task.Shipped, Actor: "ci"})).To(Succeed())
			}, task.StatusShipped),
			Entry("a task whose claim was given up mid-way", func(l *task.Log) {
				Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())
				Expect(task.Unclaim(l, folded(l), "V1", "the owner", "the implementer died mid-task")).To(Succeed())
			}, task.StatusReady),
			// A claimed task's last advancing judgment is the claim, and
			// withdrawing that is the release verb's act, with its own reason
			// and its own message. The fold agrees: its in_progress row
			// withdraws the claim rather than restoring a prior status.
			Entry("a task still in progress, whose claim the release verb gives up", func(l *task.Log) {
				Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())
			}, task.StatusInProgress),
			Entry("a task whose acceptance has already been withdrawn", func(l *task.Log) {
				Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())
				Expect(task.Close(l, folded(l), g, defs, "V1",
					task.Closing{Closer: "alice", Results: passing()})).To(Succeed())
				_, err := task.Retract(l, folded(l), g, "V1", "the owner", "the first withdrawal")
				Expect(err).NotTo(HaveOccurred())
			}, task.StatusInProgress),
		)

		It("names the release verb for a task that is merely claimed", func() {
			// The two verbs are otherwise one command apart, and a retraction
			// that silently released a claim would record a withdrawn
			// acceptance that never happened.
			Expect(task.Claim(l, folded(l), g, defs, "V1", "alice")).To(Succeed())

			_, err := task.Retract(l, folded(l), g, "V1", "the owner", "alice is not coming back")
			Expect(err).To(MatchError(task.ErrRefused))
			Expect(err).To(MatchError(ContainSubstring("release")))
		})

		It("refuses a retraction that records no reason", func() {
			accept("V1", "alice")
			tip := l.Tip()

			_, err := task.Retract(l, folded(l), g, "V1", "the owner", " ")
			Expect(err).To(MatchError(ContainSubstring("reason")))
			Expect(l.Tip()).To(Equal(tip), "the branch moved")
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusDone))
		})

		It("refuses a call that names no task and one that names no actor", func() {
			accept("V1", "alice")
			d := folded(l)

			_, err := task.Retract(l, d, g, "", "the owner", "the evidence named the wrong tree")
			Expect(err).To(MatchError(ContainSubstring("task")))
			_, err = task.Retract(l, d, g, "V1", " ", "the evidence named the wrong tree")
			Expect(err).To(MatchError(ContainSubstring("actor")))
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusDone))
		})

		It("succeeds and reports a dependent that was already claimed, rather than cascading", func() {
			// Unwinding work another agent started is worse than surfacing it,
			// so the dependent is left exactly as it was and the judgment about
			// it stays with a person.
			defs = closeDefs(map[string][]task.Blocker{"V1": nil, "V2": {claim("V1", task.ReleaseDone)}})
			g, _ = graphOf(defs)
			accept("V1", "alice")
			Expect(task.Claim(l, folded(l), g, defs, "V2", "bob")).To(Succeed())

			report := retract("V1", "the evidence was read against the wrong tree")

			Expect(report.Dependents).To(Equal([]task.Dependent{
				{Task: "V2", Status: task.StatusInProgress, Claimant: "bob"},
			}))
			Expect(stateOf(l, "V2")).To(Equal(task.State{
				Status: task.StatusInProgress, Claimant: "bob",
			}), "the dependent was cascaded")
			Expect(stateOf(l, "V1").Status).To(Equal(task.StatusInProgress))
		})

		It("reports a dependent that has merged or been accepted, which is the worse case", func() {
			// A dependent that shipped on the strength of the judgment being
			// withdrawn is the one a person most needs to be told about.
			defs = closeDefs(map[string][]task.Blocker{
				"V1": nil,
				"V2": {claim("V1", task.ReleaseDone)},
				"V3": {claim("V1", task.ReleaseDone)},
			})
			g, _ = graphOf(defs)
			register(l, "V3")
			accept("V1", "alice")
			Expect(task.Claim(l, folded(l), g, defs, "V2", "bob")).To(Succeed())
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "V2", Kind: task.Shipped, Actor: "ci"})).To(Succeed())
			accept("V3", "carol")

			Expect(retract("V1", "the evidence named the wrong tree").Dependents).
				To(Equal([]task.Dependent{
					{Task: "V2", Status: task.StatusShipped, Claimant: "bob"},
					{Task: "V3", Status: task.StatusDone, Claimant: "carol"},
				}))
		})

		It("reports nothing for a dependent nobody has started", func() {
			// No work has been done against the judgment being withdrawn, so
			// there is nothing for anybody to decide about.
			defs = closeDefs(map[string][]task.Blocker{"V1": nil, "V2": {claim("V1", task.ReleaseDone)}})
			g, _ = graphOf(defs)
			accept("V1", "alice")

			Expect(retract("V1", "the evidence named the wrong tree").Dependents).To(BeEmpty())
		})

		It("names each dependent once and in a fixed order, whatever edges it declares", func() {
			// One task can hold both kinds of edge onto one prerequisite, and
			// the report is a line per dependent rather than per edge. The
			// order is the ids', not the log's, so two readers of one log agree
			// about what it said.
			defs = closeDefs(map[string][]task.Blocker{
				"V1": nil,
				"V2": {claim("V1", task.ReleaseDone), onClose("V1", task.ReleaseDone)},
				"V3": {onClose("V1", task.ReleaseDone)},
			})
			g, _ = graphOf(defs)
			register(l, "V3")
			accept("V1", "alice")
			Expect(task.Claim(l, folded(l), g, defs, "V3", "carol")).To(Succeed())
			Expect(task.Claim(l, folded(l), g, defs, "V2", "bob")).To(Succeed())

			Expect(retract("V1", "the evidence named the wrong tree").Dependents).
				To(Equal([]task.Dependent{
					{Task: "V2", Status: task.StatusInProgress, Claimant: "bob"},
					{Task: "V3", Status: task.StatusInProgress, Claimant: "carol"},
				}))
		})

		It("reports the tasks that wait on this one and not the ones it waits on", func() {
			defs = closeDefs(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})
			g, _ = graphOf(defs)
			accept("V2", "bob")
			accept("V1", "alice")

			Expect(retract("V1", "the evidence named the wrong tree").Dependents).To(BeEmpty())
			Expect(retract("V2", "its evidence named the wrong tree too").Dependents).
				To(Equal([]task.Dependent{
					{Task: "V1", Status: task.StatusInProgress, Claimant: "alice"},
				}))
		})

		It("lets exactly one of two retractions decided from one read land", func() {
			accept("V1", "alice")
			d := folded(l)
			_, err := task.Retract(l, d, g, "V1", "the owner", "the evidence named the wrong tree")
			Expect(err).NotTo(HaveOccurred())
			landed := plumb(repo, "", "rev-parse", ref)
			objects := plumb(repo, "", "count-objects")

			report, err := task.Retract(l, d, g, "V1", "the owner", "the evidence named the wrong tree")
			Expect(err).To(MatchError(task.ErrLostRace))
			Expect(report).To(Equal(task.Retraction{}), "a retraction that lost the race reported one")
			Expect(plumb(repo, "", "rev-parse", ref)).To(Equal(landed), "the branch moved")
			Expect(plumb(repo, "", "count-objects")).To(Equal(objects), "an object was written")
		})
	})

	Describe("ClaimedDependents", func() {
		It("answers the same question of a board, which is how the finding outlives the call", func() {
			// Reconciliation reports one finding per claimed dependent long
			// after the retraction landed, so the report is a question about a
			// board rather than something only the writer can answer.
			defs = closeDefs(map[string][]task.Blocker{"V1": nil, "V2": {claim("V1", task.ReleaseDone)}})
			g, _ = graphOf(defs)
			accept("V1", "alice")
			Expect(task.Claim(l, folded(l), g, defs, "V2", "bob")).To(Succeed())
			report := retract("V1", "the evidence named the wrong tree")

			Expect(task.ClaimedDependents(g, folded(l).States(), "V1")).To(Equal(report.Dependents))
		})

		It("reports nothing for a task no definition declares, which can hold no edges", func() {
			Expect(task.ClaimedDependents(g, folded(l).States(), "GONE")).To(BeEmpty())
		})
	})
})
