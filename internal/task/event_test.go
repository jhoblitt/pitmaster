package task_test

import (
	"encoding/json"
	"reflect"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// base is the event the id specs mutate one field of at a time. Every field is
// non-zero, so every mutation below is a real change, and the combination is
// coherent: a forced close over a criterion whose command exited 1.
func base() task.Event {
	return task.Event{
		Task:      "V22",
		Kind:      task.Forced,
		Actor:     "jhoblitt (controller)",
		Reason:    "the criterion's command cannot run in the sandbox",
		DefHash:   "4f1c9f0b",
		Overrides: "criterion 2 exited 1",
		Parent:    "3a7d1e55",
		Evidence: []task.Result{{
			Criterion: 2,
			Command:   []string{"make", "check"},
			ExitCode:  1,
			Tail:      "FAIL\tgithub.com/jhoblitt/pitmaster/internal/task",
			Attested:  "read the failure by hand",
			Tree:      "9ab30c21",
		}},
	}
}

// withEvidence returns base with its first result mutated, so the id table can
// reach a Result's fields without repeating the literal.
func withEvidence(mutate func(*task.Result)) task.Event {
	e := base()
	mutate(&e.Evidence[0])
	return e
}

// allKinds is every kind the design settled on. There is no criteria artifact
// and no adjudication verb, so no CriteriaSet and no Adjudicated. Naming all
// nine here makes removing one a compile error.
func allKinds() []task.EventKind {
	return []task.EventKind{
		task.Registered, task.Claimed, task.Shipped, task.Done, task.Released,
		task.Retracted, task.Forced, task.ClosedAtAdoption, task.Adoption,
	}
}

var _ = Describe("EventKind", func() {
	It("gives every kind a distinct stored value, so two actions cannot hash alike", func() {
		kinds := allKinds()
		seen := make(map[task.EventKind]struct{}, len(kinds))
		for _, kind := range kinds {
			seen[kind] = struct{}{}
		}
		Expect(seen).To(HaveLen(len(kinds)))
	})

	// The stored values are frozen: they are hashed into every id and written
	// to the log, so renaming one would orphan every event that carries it.
	DescribeTable("stores each kind as a fixed value",
		func(kind task.EventKind, want string) {
			Expect(string(kind)).To(Equal(want))
		},
		Entry("a task entering the log", task.Registered, "registered"),
		Entry("a task claimed by an implementer", task.Claimed, "claimed"),
		Entry("a pull request carrying the task merging", task.Shipped, "shipped"),
		Entry("work closed on its criteria", task.Done, "done"),
		Entry("a blocker opening", task.Released, "released"),
		Entry("a judgment withdrawn", task.Retracted, "retracted"),
		Entry("a refusal overridden", task.Forced, "forced"),
		Entry("a task already closed when the log began", task.ClosedAtAdoption, "closed_at_adoption"),
		Entry("the boundary the log opens with", task.Adoption, "adoption"),
	)
})

var _ = Describe("Event.ID", func() {
	It("is a hex sha-256 digest", func() {
		Expect(base().ID()).To(MatchRegexp(`^[0-9a-f]{64}$`))
	})

	It("gives identical content one id", func() {
		// Built twice, independently, with the evidence list assembled a
		// different way the second time.
		second := base()
		second.Evidence = append([]task.Result(nil), base().Evidence...)
		Expect(second.ID()).To(Equal(base().ID()))
	})

	It("yields one id however many times it is computed", func() {
		e := base()
		ids := make(map[string]struct{})
		for range 100 {
			ids[e.ID()] = struct{}{}
		}
		Expect(ids).To(HaveLen(1), "the id is not deterministic; something iterates a map")
	})

	// Parent is in the hash so that a repeated intentional action stays two
	// events. Without it the second append -- same actor, same reason, same
	// evidence -- would hash to the first's id and coalesce, and the log would
	// silently lose it.
	It("keeps a repeated intentional action two events, since Parent is hashed", func() {
		first := base()
		second := base()
		second.Parent = first.ID()
		Expect(second.ID()).NotTo(Equal(first.ID()))
	})

	// A plain concatenation of the fields would let a boundary shift between
	// two of them collide. Each field is framed by its length instead.
	It("does not let a boundary shift between two fields collide", func() {
		left := task.Event{Task: "ab", Kind: "c"}
		right := task.Event{Task: "a", Kind: "bc"}
		Expect(left.ID()).NotTo(Equal(right.ID()))
	})

	// No evidence is no evidence: the wire form keeps the difference between a
	// nil list and an empty one, the content id does not.
	It("gives the same id whether a list of no evidence is nil or empty", func() {
		nilled, emptied := base(), base()
		nilled.Evidence = nil
		emptied.Evidence = []task.Result{}
		Expect(emptied.ID()).To(Equal(nilled.ID()))
	})

	// The tripwire for the table below: a field added to either struct and not
	// added to the hash would collide two distinct events, and the table alone
	// would not notice.
	It("has an entry below for every field of both structs", func() {
		Expect(reflect.TypeFor[task.Event]().NumField()).To(Equal(8),
			"Event gained or lost a field: hash it in canonical() and add an entry below")
		Expect(reflect.TypeFor[task.Result]().NumField()).To(Equal(6),
			"Result gained or lost a field: hash it in canonical() and add an entry below")
	})

	DescribeTable("changes when any field changes",
		func(mutated task.Event) {
			Expect(mutated).NotTo(Equal(base()), "the entry mutates nothing, so it proves nothing")
			Expect(mutated.ID()).NotTo(Equal(base().ID()))
		},
		Entry("Task", task.Event{
			Task: "V23", Kind: task.Forced, Actor: "jhoblitt (controller)",
			Reason:  "the criterion's command cannot run in the sandbox",
			DefHash: "4f1c9f0b", Overrides: "criterion 2 exited 1", Parent: "3a7d1e55",
			Evidence: base().Evidence,
		}),
		Entry("Kind", func() task.Event { e := base(); e.Kind = task.Done; return e }()),
		Entry("Actor", func() task.Event { e := base(); e.Actor = "jhoblitt (session 4)"; return e }()),
		Entry("Reason", func() task.Event { e := base(); e.Reason = "other"; return e }()),
		Entry("DefHash", func() task.Event { e := base(); e.DefHash = "0000dead"; return e }()),
		Entry("Overrides", func() task.Event { e := base(); e.Overrides = "criterion 3 exited 1"; return e }()),
		Entry("Parent", func() task.Event { e := base(); e.Parent = "ffffffff"; return e }()),
		Entry("Evidence, a result appended", func() task.Event {
			e := base()
			e.Evidence = append(append([]task.Result(nil), e.Evidence...), task.Result{Criterion: 3})
			return e
		}()),
		Entry("Evidence, emptied", func() task.Event { e := base(); e.Evidence = nil; return e }()),
		Entry("Evidence[0].Criterion", withEvidence(func(r *task.Result) { r.Criterion = 3 })),
		Entry("Evidence[0].Command", withEvidence(func(r *task.Result) { r.Command = []string{"make", "test"} })),
		// The same bytes, split differently: a hash that joined the arguments
		// into one string would miss this.
		Entry("Evidence[0].Command, the same text as one argument", withEvidence(func(r *task.Result) {
			r.Command = []string{"make check"}
		})),
		Entry("Evidence[0].ExitCode", withEvidence(func(r *task.Result) { r.ExitCode = 2 })),
		Entry("Evidence[0].Tail", withEvidence(func(r *task.Result) { r.Tail = "ok" })),
		Entry("Evidence[0].Attested", withEvidence(func(r *task.Result) { r.Attested = "took it on trust" })),
		Entry("Evidence[0].Tree", withEvidence(func(r *task.Result) { r.Tree = "deadbeef" })),
	)
})

var _ = Describe("Decode", func() {
	DescribeTable("round-trips what Encode wrote",
		func(build func() task.Event) {
			want := build()

			line, err := want.Encode()
			Expect(err).NotTo(HaveOccurred())

			got, err := task.Decode(line)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal(want))
			Expect(got.ID()).To(Equal(want.ID()))
		},
		Entry("every field set", base),
		Entry("an evidence list that is nil", func() task.Event {
			e := base()
			e.Evidence = nil
			return e
		}),
		Entry("an evidence list that is present but empty", func() task.Event {
			e := base()
			e.Evidence = []task.Result{}
			return e
		}),
		Entry("a result carrying no command", func() task.Event {
			e := base()
			e.Evidence = []task.Result{{Criterion: 1, Attested: "read the diff", Tree: "9ab30c21"}}
			return e
		}),
		Entry("the zero event", func() task.Event { return task.Event{} }),
	)

	It("encodes to the same bytes every time, so no map order reaches the log", func() {
		e := base()
		first, err := e.Encode()
		Expect(err).NotTo(HaveOccurred())

		for range 100 {
			again, err := e.Encode()
			Expect(err).NotTo(HaveOccurred())
			Expect(again).To(Equal(first))
		}
	})

	// Worktrees build at different times, so a binary that meets a log a newer
	// one wrote refuses it: misreading the single source of truth is worse than
	// stopping, and the message has to say how to catch up.
	It("refuses a log written to a newer schema, naming the rebuild", func() {
		line, err := json.Marshal(map[string]any{
			"v":    task.SchemaVersion + 1,
			"task": "V22",
			"kind": "done",
		})
		Expect(err).NotTo(HaveOccurred())

		_, err = task.Decode(line)
		Expect(err).To(MatchError(task.ErrSchemaTooNew))
		Expect(err).To(MatchError(ContainSubstring("make build")))
	})

	It("refuses an event carrying no schema version", func() {
		_, err := task.Decode([]byte(`{"task":"V22","kind":"done"}`))
		Expect(err).To(MatchError(task.ErrSchemaMissing))
	})

	It("refuses a line that is not an event at all", func() {
		_, err := task.Decode([]byte("not an event"))
		Expect(err).To(HaveOccurred())
	})
})
