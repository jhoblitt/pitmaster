package task_test

import (
	"slices"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// subject is the task the specs fold, so no map key has to be repeated.
const subject = "V22"

// logOf builds a log for the subject out of a sequence of kinds. Most specs
// below need nothing else: the fold reads the order and the kind, and the
// specs that care about a field set it themselves.
func logOf(kinds ...task.EventKind) []task.Event {
	events := make([]task.Event, 0, len(kinds))
	for _, kind := range kinds {
		events = append(events, task.Event{Task: subject, Kind: kind})
	}
	return events
}

// statusAfter folds the kinds in the order given and returns the subject's
// status.
func statusAfter(kinds ...task.EventKind) task.Status {
	return task.Fold(logOf(kinds...))[subject].Status
}

// reachable lists a prefix for every status the fold can be driven into.
// `Blocked` is missing on purpose: no event folds a task into it, because it
// needs the definitions and the blocker graph the status is refined against,
// so no spec can reach it. The rows the table holds for it are checked for
// existence at package init instead. `Ready` is reachable, by the one event
// that says it directly -- a withdrawn claim leaves a task nobody holds.
func reachable() []struct {
	status task.Status
	prefix []task.EventKind
} {
	return []struct {
		status task.Status
		prefix []task.EventKind
	}{
		{task.Status(""), nil},
		{task.StatusDraft, []task.EventKind{task.Registered}},
		{task.StatusInProgress, []task.EventKind{task.Registered, task.Claimed}},
		{task.StatusReady, []task.EventKind{task.Registered, task.Claimed, task.Retracted}},
		{task.StatusShipped, []task.EventKind{task.Registered, task.Shipped}},
		{task.StatusDone, []task.EventKind{task.Registered, task.Done}},
	}
}

// then appends one kind to a prefix without writing through the prefix's own
// array, which the table entries share.
func then(prefix []task.EventKind, kind task.EventKind) []task.EventKind {
	return append(slices.Clone(prefix), kind)
}

var _ = Describe("Status", func() {
	It("gives every status a distinct stored value", func() {
		statuses := []task.Status{
			task.StatusDraft, task.StatusBlocked, task.StatusReady,
			task.StatusInProgress, task.StatusShipped, task.StatusDone,
		}
		seen := make(map[task.Status]struct{}, len(statuses))
		for _, status := range statuses {
			seen[status] = struct{}{}
		}
		Expect(seen).To(HaveLen(len(statuses)))
	})

	// The stored values reach JSON and the flood bar, so they are fixed.
	DescribeTable("stores each status as a fixed value",
		func(status task.Status, want string) {
			Expect(string(status)).To(Equal(want))
		},
		Entry("registered, with no criteria yet", task.StatusDraft, "draft"),
		Entry("held by an unresolved blocker", task.StatusBlocked, "blocked"),
		Entry("startable and unclaimed", task.StatusReady, "ready"),
		Entry("claimed", task.StatusInProgress, "in_progress"),
		Entry("merged, not yet accepted", task.StatusShipped, "shipped"),
		Entry("accepted against its criteria", task.StatusDone, "done"),
	)
})

var _ = Describe("Fold", func() {
	It("folds an empty log to an empty board", func() {
		Expect(task.Fold(nil)).To(BeEmpty())
	})

	It("registers a task as a draft", func() {
		Expect(statusAfter(task.Registered)).To(Equal(task.StatusDraft))
	})

	It("folds a task already closed when the log began to done", func() {
		Expect(statusAfter(task.ClosedAtAdoption)).To(Equal(task.StatusDone))
	})

	It("folds each task in one log independently", func() {
		events := []task.Event{
			{Task: "V22", Kind: task.Registered},
			{Task: "V23", Kind: task.Registered},
			{Task: "V22", Kind: task.Claimed, Actor: "alice"},
			{Task: "V23", Kind: task.Shipped},
			{Task: "V22", Kind: task.Done},
		}

		got := task.Fold(events)
		Expect(got).To(HaveKeyWithValue("V22", task.State{Status: task.StatusDone, Claimant: "alice"}))
		Expect(got).To(HaveKeyWithValue("V23", task.State{Status: task.StatusShipped}))
	})

	// The whole table, pair by pair, for every status the fold can reach. The
	// cases that look impossible are the point: a merged pull request nobody
	// accepted has to be distinguishable from live work, and that only holds
	// if every pair has an answer written down.
	DescribeTable("folds each (status, kind) pair to the status the table names",
		func(want task.Status, kinds ...task.EventKind) {
			Expect(statusAfter(kinds...)).To(Equal(want))
		},
		// From no status at all: the log holds events for the task but has
		// never registered it. Only a registration or an adoption close can
		// give such a task a status; nothing else invents one.
		Entry("unregistered + registered", task.StatusDraft, task.Registered),
		Entry("unregistered + claimed", task.Status(""), task.Claimed),
		Entry("unregistered + shipped", task.Status(""), task.Shipped),
		Entry("unregistered + done", task.Status(""), task.Done),
		Entry("unregistered + released", task.Status(""), task.Released),
		Entry("unregistered + retracted", task.Status(""), task.Retracted),
		Entry("unregistered + forced", task.Status(""), task.Forced),
		Entry("unregistered + closed at adoption", task.StatusDone, task.ClosedAtAdoption),
		Entry("unregistered + adoption", task.Status(""), task.Adoption),

		Entry("draft + registered", task.StatusDraft, task.Registered, task.Registered),
		Entry("draft + claimed", task.StatusInProgress, task.Registered, task.Claimed),
		Entry("draft + shipped", task.StatusShipped, task.Registered, task.Shipped),
		Entry("draft + done", task.StatusDone, task.Registered, task.Done),
		// A blocker opening does not make a draft ready: ready means criteria
		// exist, which the fold cannot see.
		Entry("draft + released", task.StatusDraft, task.Registered, task.Released),
		Entry("draft + retracted", task.StatusDraft, task.Registered, task.Retracted),
		Entry("draft + forced", task.StatusDraft, task.Registered, task.Forced),
		Entry("draft + closed at adoption", task.StatusDone, task.Registered, task.ClosedAtAdoption),
		Entry("draft + adoption", task.StatusDraft, task.Registered, task.Adoption),

		Entry("in progress + registered", task.StatusInProgress, task.Registered, task.Claimed, task.Registered),
		Entry("in progress + claimed", task.StatusInProgress, task.Registered, task.Claimed, task.Claimed),
		Entry("in progress + shipped", task.StatusShipped, task.Registered, task.Claimed, task.Shipped),
		Entry("in progress + done", task.StatusDone, task.Registered, task.Claimed, task.Done),
		Entry("in progress + released", task.StatusInProgress, task.Registered, task.Claimed, task.Released),
		// Giving up a claim, which is the one path out of in progress that
		// takes no force: the task is nobody's again.
		Entry("in progress + retracted", task.StatusReady, task.Registered, task.Claimed, task.Retracted),
		Entry("in progress + forced", task.StatusInProgress, task.Registered, task.Claimed, task.Forced),
		Entry("in progress + closed at adoption", task.StatusDone, task.Registered, task.Claimed, task.ClosedAtAdoption),
		Entry("in progress + adoption", task.StatusInProgress, task.Registered, task.Claimed, task.Adoption),

		// Startable and unclaimed, which the fold reaches by a claim given
		// up. The prefix is Registered, Claimed, Retracted throughout.
		Entry("ready + registered", task.StatusReady,
			task.Registered, task.Claimed, task.Retracted, task.Registered),
		Entry("ready + claimed", task.StatusInProgress,
			task.Registered, task.Claimed, task.Retracted, task.Claimed),
		Entry("ready + shipped", task.StatusShipped,
			task.Registered, task.Claimed, task.Retracted, task.Shipped),
		Entry("ready + done", task.StatusDone,
			task.Registered, task.Claimed, task.Retracted, task.Done),
		Entry("ready + released", task.StatusReady,
			task.Registered, task.Claimed, task.Retracted, task.Released),
		Entry("ready + retracted", task.StatusReady,
			task.Registered, task.Claimed, task.Retracted, task.Retracted),
		Entry("ready + forced", task.StatusReady,
			task.Registered, task.Claimed, task.Retracted, task.Forced),
		Entry("ready + closed at adoption", task.StatusDone,
			task.Registered, task.Claimed, task.Retracted, task.ClosedAtAdoption),
		Entry("ready + adoption", task.StatusReady,
			task.Registered, task.Claimed, task.Retracted, task.Adoption),

		Entry("shipped + registered", task.StatusShipped, task.Registered, task.Shipped, task.Registered),
		// The acceptance path: claiming a shipped task is legal, and it is
		// how all 18 backfilled ships get accepted.
		Entry("shipped + claimed", task.StatusInProgress, task.Registered, task.Shipped, task.Claimed),
		// A task spans as many pull requests as it takes.
		Entry("shipped + shipped", task.StatusShipped, task.Registered, task.Shipped, task.Shipped),
		Entry("shipped + done", task.StatusDone, task.Registered, task.Shipped, task.Done),
		Entry("shipped + released", task.StatusShipped, task.Registered, task.Shipped, task.Released),
		Entry("shipped + retracted", task.StatusShipped, task.Registered, task.Shipped, task.Retracted),
		Entry("shipped + forced", task.StatusShipped, task.Registered, task.Shipped, task.Forced),
		Entry("shipped + closed at adoption", task.StatusDone, task.Registered, task.Shipped, task.ClosedAtAdoption),
		Entry("shipped + adoption", task.StatusShipped, task.Registered, task.Shipped, task.Adoption),

		Entry("done + registered", task.StatusDone, task.Registered, task.Done, task.Registered),
		// A claim after acceptance does not reopen the task: only a
		// retraction withdraws a judgment, or acceptance would be reversible
		// without a record saying so.
		Entry("done + claimed", task.StatusDone, task.Registered, task.Done, task.Claimed),
		// A follow-up pull request merging after acceptance.
		Entry("done + shipped", task.StatusDone, task.Registered, task.Done, task.Shipped),
		Entry("done + done", task.StatusDone, task.Registered, task.Done, task.Done),
		Entry("done + released", task.StatusDone, task.Registered, task.Done, task.Released),
		// Withdrawing the judgment returns the task to the status it held
		// before it, which here is the draft it was registered as.
		Entry("done + retracted", task.StatusDraft, task.Registered, task.Done, task.Retracted),
		Entry("done + forced", task.StatusDone, task.Registered, task.Done, task.Forced),
		Entry("done + closed at adoption", task.StatusDone, task.Registered, task.Done, task.ClosedAtAdoption),
		Entry("done + adoption", task.StatusDone, task.Registered, task.Done, task.Adoption),
	)

	// The tripwire for the table above: a kind added to event.go with no row
	// in the fold's table fails here, from every status a spec can reach,
	// rather than being folded by some default.
	It("has a rule for every kind from every status the log can reach", func() {
		for _, from := range reachable() {
			for _, kind := range allKinds() {
				Expect(statusAfter(then(from.prefix, kind)...)).To(BeElementOf(
					task.Status(""), task.StatusDraft, task.StatusBlocked, task.StatusReady,
					task.StatusInProgress, task.StatusShipped, task.StatusDone,
				), "status %q met kind %q", from.status, kind)
			}
		}
	})

	// An unlisted pair is a bug, not a default. Keeping the current status
	// would be the quiet answer, and a quiet answer is how a fold starts
	// reporting a state it does not actually know.
	It("panics on a pair the table does not list rather than keeping the status", func() {
		Expect(func() {
			task.Fold([]task.Event{{Task: subject, Kind: task.Registered}, {Task: subject, Kind: "invented"}})
		}).To(PanicWith(ContainSubstring("invented")))
	})

	Describe("the log's order", func() {
		// Nothing an event carries reorders the fold. Parent is the only
		// field that claims an order at all -- there is no time field, by
		// design -- and the fold does not read that claim.
		It("folds in the log's order even where Parent claims the reverse", func() {
			registered := task.Event{Task: subject, Kind: task.Registered}
			retracted := task.Event{Task: subject, Kind: task.Retracted, Parent: registered.ID()}
			// The chain says registered, retracted, done, which would leave
			// the task done. The log says registered, done, retracted, which
			// withdraws the judgment and leaves it a draft.
			done := task.Event{Task: subject, Kind: task.Done, Parent: retracted.ID()}

			got := task.Fold([]task.Event{registered, done, retracted})
			Expect(got[subject].Status).To(Equal(task.StatusDraft))
		})

		It("takes the last claim in the log's order, not the one the chain puts last", func() {
			alice := task.Event{Task: subject, Kind: task.Claimed, Actor: "alice"}
			// bob was appended at alice's tip, so a fold reading the chain
			// would end with bob holding the claim. The log holds bob first.
			bob := task.Event{Task: subject, Kind: task.Claimed, Actor: "bob", Parent: alice.ID()}

			got := task.Fold([]task.Event{{Task: subject, Kind: task.Registered}, bob, alice})
			Expect(got[subject].Claimant).To(Equal("alice"))
		})
	})

	Describe("a withdrawn judgment", func() {
		DescribeTable("returns the task to the status it held before the judgment",
			func(want task.Status, kinds ...task.EventKind) {
				Expect(statusAfter(kinds...)).To(Equal(want))
			},
			Entry("closed from shipped, so back to shipped", task.StatusShipped,
				task.Registered, task.Claimed, task.Shipped, task.Done, task.Retracted),
			Entry("closed from an acceptance claim, so back to in progress", task.StatusInProgress,
				task.Registered, task.Shipped, task.Claimed, task.Done, task.Retracted),
			Entry("closed from a draft, so back to draft", task.StatusDraft,
				task.Registered, task.Done, task.Retracted),
			// An adoption close is the close of a task the log does hold, so
			// withdrawing it leaves a registered task with no judgment rather
			// than a task the log never knew.
			Entry("closed at adoption, so back to draft", task.StatusDraft,
				task.ClosedAtAdoption, task.Retracted),
			Entry("closed, withdrawn, closed and withdrawn again", task.StatusShipped,
				task.Registered, task.Shipped, task.Done, task.Retracted, task.Done, task.Retracted),
		)

		It("clears the definition the withdrawn judgment was pinned to", func() {
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Done, DefHash: "4f1c9f0b"},
				{Task: subject, Kind: task.Retracted, Reason: "the criteria were not met"},
			})
			Expect(got[subject]).To(Equal(task.State{Status: task.StatusDraft}))
		})

		// A claim is an advancing judgment too, and withdrawing it is how a
		// task an implementer died mid-way through becomes claimable again
		// with no force (controller, 2026-12-11).
		It("frees the claim when the judgment withdrawn is the claim", func() {
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Claimed, Actor: "alice"},
				{Task: subject, Kind: task.Retracted, Actor: "the owner", Reason: "alice's session died"},
			})
			Expect(got[subject]).To(Equal(task.State{Status: task.StatusReady}))
		})

		It("leaves the claim alone when the judgment withdrawn is the acceptance", func() {
			// The same kind of event, met by a different status: the claim
			// that reached the acceptance is not what was withdrawn.
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Claimed, Actor: "alice"},
				{Task: subject, Kind: task.Done, Actor: "the owner"},
				{Task: subject, Kind: task.Retracted, Actor: "the owner", Reason: "the criteria were not met"},
			})
			Expect(got[subject]).To(Equal(task.State{
				Status: task.StatusInProgress, Claimant: "alice",
			}))
		})

		It("does not re-accept a task when the claim behind a withdrawn acceptance is given up too", func() {
			// Two withdrawals in a row, which is the sequence the fold's one
			// level of undo gets wrong if the second reads through it.
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Claimed, Actor: "alice"},
				{Task: subject, Kind: task.Done, Actor: "the owner"},
				{Task: subject, Kind: task.Retracted, Actor: "the owner", Reason: "the criteria were not met"},
				{Task: subject, Kind: task.Retracted, Actor: "the owner", Reason: "alice's session died"},
			})
			Expect(got[subject]).To(Equal(task.State{Status: task.StatusReady}))
		})
	})

	Describe("an override", func() {
		It("names the refusal it overrode", func() {
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Forced, Overrides: "criterion 2 exited 1", Reason: "the command cannot run here"},
			})
			Expect(got[subject]).To(Equal(task.State{
				Status: task.StatusDraft, Forced: true,
				ForcedOver: []string{"criterion 2 exited 1"},
			}))
		})

		// Every override is kept. Keeping only the latest would let a second
		// force erase the record of the first, and the record is the whole
		// of what the escape hatch leaves behind.
		It("keeps every refusal overridden, in the log's order and once each", func() {
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Forced, Overrides: "claim:blocked:V21"},
				{Task: subject, Kind: task.Forced, Overrides: "claim:criteria"},
				{Task: subject, Kind: task.Forced, Overrides: "claim:blocked:V21", Reason: "forced again"},
			})
			Expect(got[subject].ForcedOver).To(Equal([]string{"claim:blocked:V21", "claim:criteria"}))
		})

		It("keeps a force naming no refusal visible without reading as one", func() {
			// No verb writes such an event; a hand-edited log can hold one,
			// and an empty name in the list would read as a refusal every
			// consumer then fails to match.
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Forced, Reason: "a force somebody wrote by hand"},
			})
			Expect(got[subject].Forced).To(BeTrue())
			Expect(got[subject].ForcedOver).To(BeEmpty())
		})

		// An override stays visible. Clearing it on the next ordinary event
		// would make the exception a temporary mark instead of a record.
		It("stays on the state through every later ordinary event", func() {
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Forced, Overrides: "already claimed by a dead agent"},
				{Task: subject, Kind: task.Claimed, Actor: "bob"},
				{Task: subject, Kind: task.Shipped},
				{Task: subject, Kind: task.Done},
			})
			Expect(got[subject]).To(Equal(task.State{
				Status:   task.StatusDone,
				Claimant: "bob",
				Forced:   true, ForcedOver: []string{"already claimed by a dead agent"},
			}))
		})
	})

	Describe("an event for a task the log never registered", func() {
		It("keeps the task on the board, with no status to claim it knows one", func() {
			got := task.Fold([]task.Event{{Task: "V99", Kind: task.Claimed, Actor: "alice"}})

			Expect(got).To(HaveKey("V99"), "the event was dropped, and with it the state it carried")
			Expect(got).To(HaveKeyWithValue("V99", task.State{Claimant: "alice"}))
		})

		It("keeps the facts of every such event, not only the first", func() {
			got := task.Fold([]task.Event{
				{Task: "V99", Kind: task.Claimed, Actor: "alice"},
				{Task: "V99", Kind: task.Forced, Overrides: "the task has no definition"},
				{Task: "V99", Kind: task.Done, DefHash: "4f1c9f0b"},
			})
			Expect(got).To(HaveKeyWithValue("V99", task.State{
				Claimant: "alice", DefHash: "4f1c9f0b",
				Forced: true, ForcedOver: []string{"the task has no definition"},
			}))
		})
	})

	Describe("the adoption boundary", func() {
		It("folds into no task's state, since it names no task", func() {
			Expect(task.Fold([]task.Event{{Kind: task.Adoption, Actor: "jhoblitt"}})).To(BeEmpty())
		})

		It("leaves the events after it to fold as they would have", func() {
			got := task.Fold([]task.Event{
				{Kind: task.Adoption, Actor: "jhoblitt"},
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Claimed, Actor: "alice"},
			})
			Expect(got).To(HaveLen(1))
			Expect(got).To(HaveKeyWithValue(subject, task.State{Status: task.StatusInProgress, Claimant: "alice"}))
		})
	})

	Describe("the claimant", func() {
		It("is the actor of the latest claim", func() {
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Claimed, Actor: "alice"},
				{Task: subject, Kind: task.Claimed, Actor: "bob"},
			})
			Expect(got[subject].Claimant).To(Equal("bob"))
		})

		It("survives the ship and the close, which is where the work's provenance lives", func() {
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Claimed, Actor: "alice"},
				{Task: subject, Kind: task.Shipped},
				{Task: subject, Kind: task.Done},
			})
			Expect(got[subject]).To(Equal(task.State{Status: task.StatusDone, Claimant: "alice"}))
		})
	})

	Describe("the definition a judgment was made against", func() {
		It("is pinned by the close", func() {
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Done, DefHash: "4f1c9f0b"},
			})
			Expect(got[subject].DefHash).To(Equal("4f1c9f0b"))
		})

		// Only a judgment pins one. A later event carrying a hash would
		// otherwise re-point a judgment that was made against something else,
		// which is exactly what reconciliation compares.
		It("is not re-pointed by a later event of another kind", func() {
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Done, DefHash: "4f1c9f0b"},
				{Task: subject, Kind: task.Claimed, Actor: "bob", DefHash: "0000dead"},
			})
			Expect(got[subject].DefHash).To(Equal("4f1c9f0b"))
		})

		It("is the latest judgment's when a task is closed twice", func() {
			got := task.Fold([]task.Event{
				{Task: subject, Kind: task.Registered},
				{Task: subject, Kind: task.Done, DefHash: "4f1c9f0b"},
				{Task: subject, Kind: task.Done, DefHash: "0000dead"},
			})
			Expect(got[subject].DefHash).To(Equal("0000dead"))
		})
	})
})
