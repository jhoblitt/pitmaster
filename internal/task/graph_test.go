package task_test

import (
	"maps"
	"slices"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// everyTask is the quantifier a phase gate declares. The dialect's own
// constant is unexported, and the graph is what expands it, so the specs
// write it as a repository does.
const everyTask = "*"

// onClose builds the other half of the blocker primitive, as claim() in
// markdown_test.go builds the first. No dialect writes an on=close edge yet --
// every one of the first consumer's 263 lines is a claim gate -- so these
// specs are the only place the two operations are shown to be independent.
func onClose(id string, rel task.Release) task.Blocker {
	return task.Blocker{Task: id, On: task.OpClose, Rel: rel}
}

// criterion is one acceptance obligation, built per call: a definition
// carrying none never leaves Draft, so a spec about blockers that forgot its
// criteria would pass for the wrong reason.
func criterion() []task.Criterion {
	return []task.Criterion{{Text: "make check is green", Command: []string{"make", "check"}}}
}

// defsWith indexes definitions by id, each with one criterion.
func defsWith(blockers map[string][]task.Blocker) map[string]task.Def {
	defs := make(map[string]task.Def, len(blockers))
	for id, bs := range blockers {
		defs[id] = task.Def{ID: id, Criteria: criterion(), Blockers: bs}
	}
	return defs
}

// bareDefs is defsWith's counterpart: definitions with no criteria, which is
// what Draft means and what keeps a task there however its blockers read.
func bareDefs(blockers map[string][]task.Blocker) map[string]task.Def {
	defs := defsWith(blockers)
	for id, def := range defs {
		def.Criteria = nil
		defs[id] = def
	}
	return defs
}

// graphOf builds the graph and fails the spec on an error, which every spec
// but the ones about an unevaluable edge expects not to happen.
func graphOf(defs map[string]task.Def, findings ...task.Finding) (task.Graph, []task.Finding) {
	GinkgoHelper()
	g, found, err := task.BuildGraph(defs, findings)
	Expect(err).NotTo(HaveOccurred())
	return g, found
}

// board builds the folded states a query reads: a status per task, and the
// zero State for any task left out of it.
func board(statuses map[string]task.Status) map[string]task.State {
	states := make(map[string]task.State, len(statuses))
	for id, status := range statuses {
		states[id] = task.State{Status: status}
	}
	return states
}

// allDraft puts every definition at Draft, which is where the fold leaves a
// registered task and the only status the graph refines.
func allDraft(defs map[string]task.Def) map[string]task.State {
	states := make(map[string]task.State, len(defs))
	for id := range defs {
		states[id] = task.State{Status: task.StatusDraft}
	}
	return states
}

// msgsOf lists the messages of every finding of one kind, in the order the
// build reported them.
func msgsOf(findings []task.Finding, kind task.FindingKind) []string {
	var msgs []string
	for _, f := range findings {
		if f.Kind == kind {
			msgs = append(msgs, f.Msg)
		}
	}
	return msgs
}

var _ = Describe("BuildGraph", func() {
	It("builds an empty graph from no definitions", func() {
		g, findings, err := task.BuildGraph(nil, nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(findings).To(BeEmpty())
		Expect(g.Unresolved("V0", task.OpClaim, nil)).To(BeEmpty())
	})

	It("carries the load's findings through beside its own", func() {
		loaded := task.Finding{Kind: task.FindingUnknown, Task: "V1", Loc: "plans/V.md:7", Msg: "a prerequisite"}
		defs := defsWith(map[string][]task.Blocker{
			"V1": {claim("V2", task.ReleaseDone)},
			"V2": {claim("V1", task.ReleaseDone)},
		})

		_, findings := graphOf(defs, loaded)
		Expect(findings).To(HaveLen(2))
		Expect(findings[0]).To(Equal(loaded))
		Expect(findings[1].Kind).To(Equal(task.FindingCycle))
	})

	It("does not write through the findings it was given", func() {
		given := []task.Finding{{Kind: task.FindingUnknown, Task: "V1"}}
		defs := defsWith(map[string][]task.Blocker{"V1": {claim("V1", task.ReleaseDone)}})

		_, _, err := task.BuildGraph(defs, given)
		Expect(err).NotTo(HaveOccurred())
		Expect(given).To(HaveLen(1))
	})

	// The one thing a build refuses outright. A cycle is data in the tracked
	// repository, so it is a finding; an edge naming an operation or a release
	// no gate implements is a defect in a Grammar, and carrying it would leave
	// an edge that matches no query -- the silent drop the whole design is
	// against.
	DescribeTable("refuses an edge it could never evaluate",
		func(blocker task.Blocker, want string) {
			defs := defsWith(map[string][]task.Blocker{"V37": {blocker}, "V32": nil})

			_, findings, err := task.BuildGraph(defs, nil)
			Expect(err).To(MatchError(ContainSubstring(want)))
			Expect(err).To(MatchError(ContainSubstring("V37")))
			Expect(err).To(MatchError(ContainSubstring("V32")))
			Expect(findings).To(BeEmpty())
		},
		Entry("an operation no gate implements",
			task.Blocker{Task: "V32", On: "whenever", Rel: task.ReleaseDone}, `operation "whenever"`),
		Entry("an operation left unset",
			task.Blocker{Task: "V32", Rel: task.ReleaseDone}, `operation ""`),
		Entry("a release condition no gate implements",
			task.Blocker{Task: "V32", On: task.OpClaim, Rel: "someday"}, `release condition "someday"`),
		Entry("a release condition left unset",
			task.Blocker{Task: "V32", On: task.OpClaim}, `release condition ""`),
	)
})

var _ = Describe("the * quantifier", func() {
	It("expands to every task except the one declaring it", func() {
		defs := defsWith(map[string][]task.Blocker{
			"T-gate": {claim(everyTask, task.ReleaseDone)},
			"V0":     nil,
			"V1":     nil,
		})

		g, _ := graphOf(defs)
		Expect(g.Unresolved("T-gate", task.OpClaim, allDraft(defs))).To(Equal([]string{"V0", "V1"}))
	})

	It("leaves the phase gate with nothing to wait for when it is the only task", func() {
		defs := defsWith(map[string][]task.Blocker{"T-gate": {claim(everyTask, task.ReleaseDone)}})

		g, findings := graphOf(defs)
		Expect(g.Unresolved("T-gate", task.OpClaim, allDraft(defs))).To(BeEmpty())
		Expect(findings).To(BeEmpty())
	})

	It("never reports the quantifier itself as a prerequisite", func() {
		defs := defsWith(map[string][]task.Blocker{
			"T-gate": {claim(everyTask, task.ReleaseDone)},
			"V0":     nil,
		})

		g, _ := graphOf(defs)
		Expect(g.Unresolved("T-gate", task.OpClaim, allDraft(defs))).NotTo(ContainElement(everyTask))
	})

	It("carries the expansion's release condition to every task it names", func() {
		defs := defsWith(map[string][]task.Blocker{
			"T-gate": {claim(everyTask, task.ReleaseMerged)},
			"V0":     nil,
			"V1":     nil,
		})

		g, _ := graphOf(defs)
		got := g.Unresolved("T-gate", task.OpClaim, board(map[string]task.Status{
			"V0": task.StatusShipped,
			"V1": task.StatusDraft,
		}))
		Expect(got).To(Equal([]string{"V1"}))
	})

	It("names a prerequisite once when the quantifier and an explicit edge both name it", func() {
		defs := defsWith(map[string][]task.Blocker{
			"T-gate": {claim(everyTask, task.ReleaseDone), claim("V0", task.ReleaseMerged)},
			"V0":     nil,
		})

		g, _ := graphOf(defs)
		Expect(g.Unresolved("T-gate", task.OpClaim, allDraft(defs))).To(Equal([]string{"V0"}))
	})

	It("keeps the stricter of two edges on one prerequisite", func() {
		// `*` asks for done and the explicit edge for merged, so a shipped
		// prerequisite satisfies one and not the other: the task waits.
		defs := defsWith(map[string][]task.Blocker{
			"T-gate": {claim(everyTask, task.ReleaseDone), claim("V0", task.ReleaseMerged)},
			"V0":     nil,
		})

		g, _ := graphOf(defs)
		got := g.Unresolved("T-gate", task.OpClaim, board(map[string]task.Status{"V0": task.StatusShipped}))
		Expect(got).To(Equal([]string{"V0"}))
	})
})

var _ = Describe("a range in a declaration", func() {
	// The expansion happens where the declaration is read, which is before
	// anything splits a task: `BC-23 to BC-26` means nothing once an endpoint
	// becomes two tasks. The graph's part of the rule is that what reaches it
	// is already explicit, so this spec drives the whole path -- dialect, then
	// build -- rather than asserting the graph alone.
	It("reaches the graph as explicit ids, never as the range", func() {
		grammar, err := task.NewGrammar(dialect)
		Expect(err).NotTo(HaveOccurred())

		defs := defsWith(map[string][]task.Blocker{
			"V11": nil, "V0": nil, "V1": nil, "V2": nil, "V3": nil, "V4": nil,
		})
		dec := task.Declared{
			Def: task.Def{ID: "V11"}, Dep: "V1 to V3.", HasDep: true,
			Path: "plans/V-versioning.md", DepLine: 9, HeadingLine: 7,
		}
		blockers, found := grammar.Blockers(dec, defs)
		Expect(found).To(BeEmpty())

		subject := defs["V11"]
		subject.Blockers = blockers
		defs["V11"] = subject

		g, findings := graphOf(defs)
		Expect(findings).To(BeEmpty())
		Expect(g.Unresolved("V11", task.OpClaim, allDraft(defs))).To(Equal([]string{"V1", "V2", "V3"}))
	})
})

var _ = Describe("cycles", func() {
	It("reports the real BC-26 and BC-27 loop as a finding and still builds", func() {
		// `main` holds this loop today. A build that failed on it would fail
		// every verb on the day the tool lands, so it is a finding.
		defs := defsWith(map[string][]task.Blocker{
			"BC-26": {claim("BC-27", task.ReleaseDone)},
			"BC-27": {claim("BC-26", task.ReleaseDone)},
		})

		g, findings := graphOf(defs)
		Expect(msgsOf(findings, task.FindingCycle)).To(Equal([]string{
			"the blocker graph holds a cycle: BC-26 -> BC-27 -> BC-26",
		}))
		Expect(findings[0].Task).To(Equal("BC-26"))
		// The lookup still answers: a cycle must not brick the verbs.
		Expect(g.Unresolved("BC-26", task.OpClaim, allDraft(defs))).To(Equal([]string{"BC-27"}))
	})

	It("reports a self-edge as a cycle", func() {
		defs := defsWith(map[string][]task.Blocker{"V15b": {claim("V15b", task.ReleaseDone)}})

		_, findings := graphOf(defs)
		Expect(msgsOf(findings, task.FindingCycle)).To(Equal([]string{
			"the blocker graph holds a cycle: V15b -> V15b",
		}))
	})

	It("reports a loop that mixes claim and close", func() {
		// The two operations are independent for a query and not for a loop:
		// waiting to start on a task that cannot close until you do is a
		// deadlock whichever gate each edge holds.
		defs := defsWith(map[string][]task.Blocker{
			"V1": {claim("V2", task.ReleaseDone)},
			"V2": {onClose("V1", task.ReleaseDone)},
		})

		_, findings := graphOf(defs)
		Expect(msgsOf(findings, task.FindingCycle)).To(Equal([]string{
			"the blocker graph holds a cycle: V1 -> V2 -> V1",
		}))
	})

	It("names every task of a longer loop in order", func() {
		defs := defsWith(map[string][]task.Blocker{
			"V1": {claim("V2", task.ReleaseDone)},
			"V2": {claim("V3", task.ReleaseDone)},
			"V3": {claim("V1", task.ReleaseDone)},
		})

		_, findings := graphOf(defs)
		Expect(msgsOf(findings, task.FindingCycle)).To(Equal([]string{
			"the blocker graph holds a cycle: V1 -> V2 -> V3 -> V1",
		}))
	})

	It("reports no cycle for a diamond", func() {
		// Two paths to one task is the shape a naive visited-set search calls
		// a cycle, and it is the commonest shape a plan has.
		defs := defsWith(map[string][]task.Blocker{
			"V4": {claim("V2", task.ReleaseDone), claim("V3", task.ReleaseDone)},
			"V2": {claim("V1", task.ReleaseDone)},
			"V3": {claim("V1", task.ReleaseDone)},
			"V1": nil,
		})

		_, findings := graphOf(defs)
		Expect(findings).To(BeEmpty())
	})

	It("reports no cycle for a declaration naming a task twice", func() {
		defs := defsWith(map[string][]task.Blocker{
			"V2": {claim("V1", task.ReleaseDone), claim("V1", task.ReleaseMerged)},
			"V1": nil,
		})

		_, findings := graphOf(defs)
		Expect(findings).To(BeEmpty())
	})

	It("reports no cycle for an edge to a task no definition declares", func() {
		// A missing prerequisite is unresolved and named, which is a different
		// report; it is not a loop and must not be dressed up as one.
		defs := defsWith(map[string][]task.Blocker{"V1": {claim("GONE", task.ReleaseDone)}})

		_, findings := graphOf(defs)
		Expect(findings).To(BeEmpty())
	})

	It("reports each loop of two that share a task", func() {
		defs := defsWith(map[string][]task.Blocker{
			"V1": {claim("V2", task.ReleaseDone), claim("V3", task.ReleaseDone)},
			"V2": {claim("V1", task.ReleaseDone)},
			"V3": {claim("V1", task.ReleaseDone)},
		})

		_, findings := graphOf(defs)
		Expect(msgsOf(findings, task.FindingCycle)).To(Equal([]string{
			"the blocker graph holds a cycle: V1 -> V2 -> V1",
			"the blocker graph holds a cycle: V1 -> V3 -> V1",
		}))
	})

	It("reports one loop once however the definitions were handed over", func() {
		// Map iteration is random per run, so a search that started wherever
		// the range landed would report this loop from a different task each
		// time and make the finding set unstable.
		defs := defsWith(map[string][]task.Blocker{
			"V1": {claim("V2", task.ReleaseDone)},
			"V2": {claim("V1", task.ReleaseDone)},
			"V7": nil, "V8": nil, "V9": nil, "S1": nil, "S2": nil,
		})

		for range 20 {
			_, findings := graphOf(defs)
			Expect(msgsOf(findings, task.FindingCycle)).To(Equal([]string{
				"the blocker graph holds a cycle: V1 -> V2 -> V1",
			}))
		}
	})
})

var _ = Describe("Graph.Unresolved", func() {
	// The whole release rule, condition against prerequisite status. The
	// shipped row is the one that matters: a task waiting on "V32 merged" is
	// claimable the moment V32 ships, and a task waiting on V32 is not.
	DescribeTable("resolves a blocker only once its prerequisite reaches the release it names",
		func(rel task.Release, prereq task.Status, resolved bool) {
			defs := defsWith(map[string][]task.Blocker{"V37": {claim("V32", rel)}, "V32": nil})

			g, _ := graphOf(defs)
			got := g.Unresolved("V37", task.OpClaim, board(map[string]task.Status{"V32": prereq}))
			if resolved {
				Expect(got).To(BeEmpty())
				return
			}
			Expect(got).To(Equal([]string{"V32"}))
		},
		Entry("merged, prerequisite never registered", task.ReleaseMerged, task.Status(""), false),
		Entry("merged, prerequisite a draft", task.ReleaseMerged, task.StatusDraft, false),
		Entry("merged, prerequisite blocked", task.ReleaseMerged, task.StatusBlocked, false),
		Entry("merged, prerequisite ready", task.ReleaseMerged, task.StatusReady, false),
		Entry("merged, prerequisite claimed", task.ReleaseMerged, task.StatusInProgress, false),
		Entry("merged, prerequisite shipped", task.ReleaseMerged, task.StatusShipped, true),
		Entry("merged, prerequisite accepted", task.ReleaseMerged, task.StatusDone, true),
		Entry("done, prerequisite never registered", task.ReleaseDone, task.Status(""), false),
		Entry("done, prerequisite a draft", task.ReleaseDone, task.StatusDraft, false),
		Entry("done, prerequisite blocked", task.ReleaseDone, task.StatusBlocked, false),
		Entry("done, prerequisite ready", task.ReleaseDone, task.StatusReady, false),
		Entry("done, prerequisite claimed", task.ReleaseDone, task.StatusInProgress, false),
		Entry("done, prerequisite shipped", task.ReleaseDone, task.StatusShipped, false),
		Entry("done, prerequisite accepted", task.ReleaseDone, task.StatusDone, true),
	)

	It("holds a task whose prerequisite the log has no events for at all", func() {
		defs := defsWith(map[string][]task.Blocker{"V37": {claim("V32", task.ReleaseMerged)}, "V32": nil})

		g, _ := graphOf(defs)
		Expect(g.Unresolved("V37", task.OpClaim, nil)).To(Equal([]string{"V32"}))
	})

	It("names a prerequisite no definition declares", func() {
		defs := defsWith(map[string][]task.Blocker{"V11": {claim("V5b", task.ReleaseDone)}})

		g, _ := graphOf(defs)
		Expect(g.Unresolved("V11", task.OpClaim, allDraft(defs))).To(Equal([]string{"V5b"}))
	})

	It("names a prerequisite no definition declares even when the log calls it done", func() {
		// The fail-safe direction. A definition is what says what accepting
		// the prerequisite meant; resolving a typo'd id on a status alone
		// would let a mistyped edge be satisfied by a coincidence of naming.
		defs := defsWith(map[string][]task.Blocker{"V11": {claim("V5b", task.ReleaseDone)}})

		g, _ := graphOf(defs)
		got := g.Unresolved("V11", task.OpClaim, board(map[string]task.Status{"V5b": task.StatusDone}))
		Expect(got).To(Equal([]string{"V5b"}))
	})

	It("holds a claim and a close independently", func() {
		defs := defsWith(map[string][]task.Blocker{
			"V1": {claim("V2", task.ReleaseDone), onClose("V3", task.ReleaseDone)},
			"V2": nil, "V3": nil,
		})

		g, _ := graphOf(defs)
		st := board(map[string]task.Status{"V2": task.StatusDone, "V3": task.StatusDraft})
		Expect(g.Unresolved("V1", task.OpClaim, st)).To(BeEmpty())
		Expect(g.Unresolved("V1", task.OpClose, st)).To(Equal([]string{"V3"}))
	})

	It("leaves a task claimable while an acceptance blocker holds it", func() {
		defs := defsWith(map[string][]task.Blocker{"V1": {onClose("V2", task.ReleaseDone)}, "V2": nil})

		g, _ := graphOf(defs)
		Expect(g.Unresolved("V1", task.OpClaim, allDraft(defs))).To(BeEmpty())
	})

	It("names every unresolved prerequisite once, in a stable order", func() {
		defs := defsWith(map[string][]task.Blocker{
			"V9": {
				claim("V3", task.ReleaseDone), claim("V1", task.ReleaseDone),
				claim("V2", task.ReleaseMerged), claim("V1", task.ReleaseMerged),
			},
			"V1": nil, "V2": nil, "V3": nil,
		})

		g, _ := graphOf(defs)
		Expect(g.Unresolved("V9", task.OpClaim, allDraft(defs))).To(Equal([]string{"V1", "V2", "V3"}))
	})

	It("reports nothing for a task no definition declares", func() {
		// Unresolved answers with prerequisites, and an unknown task's are
		// unknown rather than none. Refine is what refuses to call it ready.
		g, _ := graphOf(defsWith(map[string][]task.Blocker{"V1": nil}))
		Expect(g.Unresolved("GONE", task.OpClaim, nil)).To(BeEmpty())
	})

	It("reports nothing for a task that declares no prerequisites", func() {
		defs := defsWith(map[string][]task.Blocker{"V1": nil})

		g, _ := graphOf(defs)
		Expect(g.Unresolved("V1", task.OpClaim, allDraft(defs))).To(BeEmpty())
	})
})

var _ = Describe("Graph.Incomplete", func() {
	// Which findings mean a definition was not read in full. A gate reads
	// this instead of the finding list, and the direction is deliberate: a
	// kind nobody has classified counts as incomplete, because the cost of
	// holding a task that was startable is a question, and the cost of
	// releasing one that was not is the failure this design exists to stop.
	DescribeTable("holds a task a finding says was not read in full",
		func(kind task.FindingKind, incomplete bool) {
			defs := defsWith(map[string][]task.Blocker{"V22": nil})

			g, _ := graphOf(defs, task.Finding{Kind: kind, Task: "V22", Loc: "plans/V.md:7", Msg: "a finding"})
			Expect(g.Incomplete("V22")).To(Equal(incomplete))
		},
		Entry("a declaration read but not settled", task.FindingFlagged, true),
		Entry("a declaration that does not parse", task.FindingUnparsed, true),
		Entry("a second definition claiming the id, whose declaration was never read",
			task.FindingDuplicate, true),
		Entry("a prerequisite naming an id no definition declares, which was read",
			task.FindingUnknown, false),
		Entry("a kind this build does not classify", task.FindingKind("whatever"), true),
	)

	It("reports a task no finding named as read in full", func() {
		g, _ := graphOf(defsWith(map[string][]task.Blocker{"V22": nil}))
		Expect(g.Incomplete("V22")).To(BeFalse())
	})

	It("holds only the task a finding names", func() {
		defs := defsWith(map[string][]task.Blocker{"V22": nil, "V23": nil})

		g, _ := graphOf(defs, task.Finding{Kind: task.FindingFlagged, Task: "V22"})
		Expect(g.Incomplete("V22")).To(BeTrue())
		Expect(g.Incomplete("V23")).To(BeFalse())
	})

	It("ignores a finding that names no task", func() {
		defs := defsWith(map[string][]task.Blocker{"V22": nil})

		g, _ := graphOf(defs, task.Finding{Kind: task.FindingFlagged, Loc: "plans/V.md"})
		Expect(g.Incomplete("V22")).To(BeFalse())
		Expect(g.Incomplete("")).To(BeFalse())
	})

	It("holds a task a finding names that no definition declares", func() {
		g, _ := graphOf(nil, task.Finding{Kind: task.FindingUnparsed, Task: "V22"})
		Expect(g.Incomplete("V22")).To(BeTrue())
	})
})

var _ = Describe("Graph.Declares", func() {
	// What makes an edge evaluable. A prerequisite nothing declares never
	// opens, and the gates say so by name rather than reporting it as a task
	// that has not shipped yet.
	It("answers for every task a definition declares, prerequisites and all", func() {
		g, _ := graphOf(defsWith(map[string][]task.Blocker{
			"V1": {claim("V2", task.ReleaseDone)},
			"V2": nil,
		}))
		Expect(g.Declares("V1")).To(BeTrue())
		Expect(g.Declares("V2")).To(BeTrue())
	})

	It("answers false for an id no definition declares, however it was referred to", func() {
		g, _ := graphOf(defsWith(map[string][]task.Blocker{
			"V1": {claim("BC-99", task.ReleaseDone)},
		}))
		Expect(g.Declares("BC-99")).To(BeFalse())
		Expect(g.Declares("")).To(BeFalse())
	})
})

var _ = Describe("Graph.Refine", func() {
	// Where Blocked and Ready come from. The fold leaves a registered task a
	// Draft because the log does not know what a task depends on; this is the
	// other half, and it refines nothing past the claim gate, because a
	// claimed or merged task is work the log says happened and a blocker is no
	// reason to relabel it.
	It("calls a draft with criteria and no unresolved blocker ready", func() {
		defs := defsWith(map[string][]task.Blocker{"V1": nil})

		g, _ := graphOf(defs)
		Expect(g.Refine("V1", allDraft(defs))).To(Equal(task.StatusReady))
	})

	It("calls a draft an unresolved claim blocker holds blocked", func() {
		defs := defsWith(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})

		g, _ := graphOf(defs)
		Expect(g.Refine("V1", allDraft(defs))).To(Equal(task.StatusBlocked))
	})

	It("calls a blocked task ready once its prerequisite is accepted", func() {
		defs := defsWith(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})

		g, _ := graphOf(defs)
		st := board(map[string]task.Status{"V1": task.StatusDraft, "V2": task.StatusDone})
		Expect(g.Refine("V1", st)).To(Equal(task.StatusReady))
	})

	It("ignores an acceptance blocker when deciding whether a task is ready", func() {
		defs := defsWith(map[string][]task.Blocker{"V1": {onClose("V2", task.ReleaseDone)}, "V2": nil})

		g, _ := graphOf(defs)
		Expect(g.Refine("V1", allDraft(defs))).To(Equal(task.StatusReady))
	})

	It("leaves a task with no criteria a draft, blockers resolved or not", func() {
		// Draft is the floor: a task nobody has said what finished means for
		// is not ready, whatever its prerequisites have done.
		defs := bareDefs(map[string][]task.Blocker{"V1": nil})

		g, _ := graphOf(defs)
		Expect(g.Refine("V1", allDraft(defs))).To(Equal(task.StatusDraft))
	})

	It("leaves a task with no criteria a draft rather than calling it blocked", func() {
		defs := bareDefs(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})

		g, _ := graphOf(defs)
		Expect(g.Refine("V1", allDraft(defs))).To(Equal(task.StatusDraft))
	})

	It("never calls a task ready whose blocker list was not read in full", func() {
		// The fail-safe the signature exists for. A flagged declaration takes
		// no blockers at all, so the task looks unblocked to every query; it
		// is held at Draft because an edge nobody read says otherwise, and
		// nothing downstream could detect the difference.
		defs := defsWith(map[string][]task.Blocker{"V1": nil})

		g, _ := graphOf(defs, task.Finding{Kind: task.FindingFlagged, Task: "V1", Loc: "plans/V.md:7"})
		Expect(g.Unresolved("V1", task.OpClaim, allDraft(defs))).To(BeEmpty())
		Expect(g.Refine("V1", allDraft(defs))).To(Equal(task.StatusDraft))
	})

	It("never calls a task ready that a cycle holds", func() {
		defs := defsWith(map[string][]task.Blocker{
			"BC-26": {claim("BC-27", task.ReleaseDone)},
			"BC-27": {claim("BC-26", task.ReleaseDone)},
		})

		g, _ := graphOf(defs)
		Expect(g.Refine("BC-26", allDraft(defs))).To(Equal(task.StatusBlocked))
	})

	It("never calls a task ready that no definition declares", func() {
		g, _ := graphOf(defsWith(map[string][]task.Blocker{"V1": nil}))
		Expect(g.Refine("GONE", board(map[string]task.Status{"GONE": task.StatusDraft}))).
			To(Equal(task.StatusDraft))
	})

	// A claim given up is the one event that folds a task to Ready, and all
	// it says is that nobody holds the task. The definitions' half of the
	// question is asked again, because a blocker can have closed behind the
	// claim and criteria can have been deleted while it was held.
	Describe("a task the log folded to ready", func() {
		It("stays ready where the definitions still say startable", func() {
			defs := defsWith(map[string][]task.Blocker{"V1": nil})

			g, _ := graphOf(defs)
			Expect(g.Refine("V1", board(map[string]task.Status{"V1": task.StatusReady}))).
				To(Equal(task.StatusReady))
		})

		It("is blocked where a prerequisite closed behind the claim", func() {
			defs := defsWith(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})

			g, _ := graphOf(defs)
			st := board(map[string]task.Status{"V1": task.StatusReady, "V2": task.StatusDraft})
			Expect(g.Refine("V1", st)).To(Equal(task.StatusBlocked))
		})

		It("is a draft where the criteria it was claimed against are gone", func() {
			defs := bareDefs(map[string][]task.Blocker{"V1": nil})

			g, _ := graphOf(defs)
			Expect(g.Refine("V1", board(map[string]task.Status{"V1": task.StatusReady}))).
				To(Equal(task.StatusDraft))
		})
	})

	DescribeTable("leaves every status past the claim gate as the log folded it",
		func(folded task.Status) {
			defs := defsWith(map[string][]task.Blocker{"V1": {claim("V2", task.ReleaseDone)}, "V2": nil})

			g, _ := graphOf(defs)
			Expect(g.Refine("V1", board(map[string]task.Status{"V1": folded}))).To(Equal(folded))
		},
		Entry("a task the log never registered", task.Status("")),
		Entry("a claimed task, which the gate already let start", task.StatusInProgress),
		Entry("a merged task, which is the status this tool exists to show", task.StatusShipped),
		Entry("an accepted task", task.StatusDone),
	)

	It("reports no status for a task the log holds no events for", func() {
		defs := defsWith(map[string][]task.Blocker{"V1": nil})

		g, _ := graphOf(defs)
		Expect(g.Refine("V1", nil)).To(Equal(task.Status("")))
	})
})

// The whole path, from the plan files to a refined status. The specs above
// hand BuildGraph definitions built in Go, which cannot show that what a load
// actually produces reaches the graph intact: the quantifier as a blocker, the
// findings that mean a declaration was not read in full, and a prerequisite
// naming an id nothing declares. The fixture repository has one of each.
var _ = Describe("the graph of the fixture repository", func() {
	var (
		defs     map[string]task.Def
		findings []task.Finding
		g        task.Graph
	)

	// load reads the fixture, with any extra files written over it, and builds
	// the graph from what the load returned -- definitions AND findings, which
	// is the seam this task exists to get right.
	load := func(extra map[string]string) {
		GinkgoHelper()
		repo := fixtureRepo(extra)
		cfg, err := task.LoadConfig(repo, "HEAD")
		Expect(err).NotTo(HaveOccurred())
		defs, findings, err = task.LoadDefs(repo, "HEAD", cfg)
		Expect(err).NotTo(HaveOccurred())
		g, findings = graphOf(defs, findings...)
	}

	BeforeEach(func() { load(nil) })

	It("expands the fixture's quantifier to every other definition", func() {
		// S6's declaration is `*`. Expected from the loaded set rather than
		// written out, so the rule is asserted and not the fixture's size.
		want := slices.DeleteFunc(slices.Sorted(maps.Keys(defs)), func(id string) bool { return id == "S6" })

		Expect(want).To(ContainElements("S0", "T-1", "WP-22", "V0"))
		Expect(g.Unresolved("S6", task.OpClaim, allDraft(defs))).To(Equal(want))
	})

	It("finds no loop in the fixture", func() {
		Expect(msgsOf(findings, task.FindingCycle)).To(BeEmpty())
	})

	It("carries every finding the load made", func() {
		Expect(findings).To(HaveLen(7))
	})

	DescribeTable("holds each task the load could not read in full",
		func(id string, incomplete bool) {
			Expect(g.Incomplete(id)).To(Equal(incomplete))
		},
		Entry("V6, whose rationale names an id its list does not", "V6", true),
		Entry("V12, which carries no declaration at all", "V12", true),
		Entry("V9, whose declaration is a quantifier nothing can expand", "V9", true),
		Entry("V11, whose range reads backwards", "V11", true),
		Entry("S1, which a second definition also claims", "S1", true),
		Entry("V8, whose prerequisite was read and names a task nothing declares", "V8", false),
		Entry("S0, which declares nothing and reads clean", "S0", false),
		Entry("S2, whose two prerequisites both read clean", "S2", false),
		Entry("ZZ-1, a criteria file no definition claims", "ZZ-1", false),
	)

	It("names V8's prerequisite that no definition declares", func() {
		Expect(g.Unresolved("V8", task.OpClaim, allDraft(defs))).To(Equal([]string{"V99"}))
	})

	It("makes T-1 claimable once V0 has merged, before anyone accepts V0", func() {
		// The real case the two release conditions exist for. T-1 waits on
		// WP-22 and on `V0 merged`.
		st := allDraft(defs)
		st["WP-22"] = task.State{Status: task.StatusDone}
		st["V0"] = task.State{Status: task.StatusShipped}
		Expect(g.Unresolved("T-1", task.OpClaim, st)).To(BeEmpty())

		st["V0"] = task.State{Status: task.StatusInProgress}
		Expect(g.Unresolved("T-1", task.OpClaim, st)).To(Equal([]string{"V0"}))
	})

	It("calls S2 blocked until its prerequisites are accepted, then ready", func() {
		// S2 is the fixture's only task with criteria, so it is the only one
		// that can leave Draft at all.
		Expect(g.Refine("S2", allDraft(defs))).To(Equal(task.StatusBlocked))

		st := allDraft(defs)
		st["S0"] = task.State{Status: task.StatusDone}
		st["S1"] = task.State{Status: task.StatusDone}
		Expect(g.Refine("S2", st)).To(Equal(task.StatusReady))
	})

	It("leaves the fixture's tasks with no criteria at draft", func() {
		st := allDraft(defs)
		for id := range defs {
			st[id] = task.State{Status: task.StatusDone}
		}
		st["S0"] = task.State{Status: task.StatusDraft}
		Expect(g.Refine("S0", st)).To(Equal(task.StatusDraft))
	})

	It("never calls a flagged task ready, even once it has criteria", func() {
		// The fail-safe on real data, and the only spec that can isolate it:
		// V6's rationale names V4 and V1, so its declaration took NO blockers
		// and every query reads it as unblocked. Give it criteria and nothing
		// but the load's finding stands between it and Ready.
		load(map[string]string{"criteria/V6.yml": "- text: \"the owner has settled the line\"\n"})

		Expect(defs["V6"].Criteria).To(HaveLen(1))
		Expect(defs["V6"].Blockers).To(BeEmpty())
		Expect(g.Unresolved("V6", task.OpClaim, allDraft(defs))).To(BeEmpty())
		Expect(g.Incomplete("V6")).To(BeTrue())
		Expect(g.Refine("V6", allDraft(defs))).To(Equal(task.StatusDraft))
	})
})
