package task_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

var _ = Describe("a task's definition", func() {
	Describe("ids", func() {
		It("compares case-insensitively, and nothing else", func() {
			Expect(task.SameID("t-9", "T-9")).To(BeTrue())
			Expect(task.SameID("T-9", "T-10")).To(BeFalse())
			Expect(task.SameID(" T-9", "T-9")).To(BeFalse(), "padding is not normalized away; it is refused")
			Expect(task.NormalizeID("BC-28d")).To(Equal("bc-28d"))
		})

		It("refuses a spelling nothing downstream could handle", func() {
			Expect(task.ValidID("T-9")).To(Succeed())
			Expect(task.ValidID("t-gate")).To(Succeed())
			Expect(task.ValidID("")).To(MatchError(ContainSubstring("empty")))
			Expect(task.ValidID(" T-9")).To(MatchError(ContainSubstring("whitespace")))
			Expect(task.ValidID("T 9")).To(MatchError(ContainSubstring("shell splits")))
			Expect(task.ValidID("T\n9")).To(MatchError(ContainSubstring("shell splits")))
			Expect(task.ValidID("T\x1b9")).To(MatchError(ContainSubstring("terminal acts on")))
			// A refusal's name is colon-separated, and a force quotes one back.
			Expect(task.ValidID("start:T-9")).To(MatchError(ContainSubstring("refusal")))
		})
	})

	Describe("actors", func() {
		It("takes a login or a session label, spaces and all", func() {
			Expect(task.ValidActor("jhoblitt")).To(Succeed())
			Expect(task.ValidActor("pitmaster sync")).To(Succeed())
		})

		It("refuses one a refusal's name could not carry, or a terminal would act on", func() {
			Expect(task.ValidActor("opus:worker-3")).To(MatchError(ContainSubstring("refusal")))
			Expect(task.ValidActor("an\x1bactor")).To(MatchError(ContainSubstring("terminal acts on")))
			Expect(task.ValidActor(" padded ")).To(MatchError(ContainSubstring("whitespace")))
		})
	})

	Describe("tags", func() {
		It("takes Kubernetes label semantics", func() {
			Expect(task.ValidTag("unit", "T")).To(Succeed())
			Expect(task.ValidTag("area", "tooling")).To(Succeed())
			Expect(task.ValidTag("rgw-go.example.com/unit", "T")).To(Succeed())
			Expect(task.ValidTag("marked", "")).To(Succeed(), "a tag may mark rather than measure")
		})

		It("refuses a key or a value that is not a name", func() {
			Expect(task.ValidTag("", "T")).To(MatchError(ContainSubstring("names nothing")))
			Expect(task.ValidTag("/unit", "T")).To(MatchError(ContainSubstring("prefix is empty")))
			Expect(task.ValidTag("unit/", "T")).To(MatchError(ContainSubstring("names nothing")))
			Expect(task.ValidTag("-unit", "T")).To(MatchError(ContainSubstring("alphanumeric")))
			Expect(task.ValidTag("unit", "a value with spaces")).To(MatchError(ContainSubstring("alphanumeric")))
			Expect(task.ValidTag("unit", longName(64))).To(MatchError(ContainSubstring("63 is the most")))
		})
	})

	Describe("ValidateDef", func() {
		It("takes a definition with nothing but an id and a title", func() {
			Expect(task.ValidateDef(task.Def{ID: "T-9", Title: "registration is cheap"})).To(Succeed())
		})

		It("refuses a criterion with no name, and two criteria with one name", func() {
			unnamed := task.Def{ID: "T-9", Criteria: []task.Criterion{{Text: "something holds"}}}
			Expect(task.ValidateDef(unnamed)).To(MatchError(ContainSubstring("has no name")))

			twice := task.Def{ID: "T-9", Criteria: []task.Criterion{
				{Name: "scripts", Text: "the scripts read the new format"},
				{Name: "scripts", Text: "something else"},
			}}
			Expect(task.ValidateDef(twice)).To(MatchError(ContainSubstring(`two criteria called "scripts"`)))
		})

		It("refuses a criterion whose name a refusal could not carry", func() {
			Expect(task.ValidateDef(task.Def{ID: "T-9", Criteria: []task.Criterion{
				{Name: "close:uncovered", Text: "t"},
			}})).To(MatchError(ContainSubstring("refusal")))
		})

		It("refuses a criterion with no text, since nothing would say what it asks for", func() {
			Expect(task.ValidateDef(task.Def{ID: "T-9", Criteria: []task.Criterion{
				{Name: "scripts", Text: "   "},
			}})).To(MatchError(ContainSubstring("no text")))
		})

		It("refuses a dependency on itself and a dependency declared twice", func() {
			Expect(task.ValidateDef(task.Def{ID: "T-9", Dependencies: []string{"t-9"}})).
				To(MatchError(ContainSubstring("cannot wait for itself")))
			Expect(task.ValidateDef(task.Def{ID: "T-9", Dependencies: []string{"V33", "v33"}})).
				To(MatchError(ContainSubstring("twice")))
		})
	})

	Describe("a definition's criteria", func() {
		def := func() task.Def {
			return task.Def{ID: "T-9", Criteria: []task.Criterion{
				{Name: "gc-column", Text: "the GC column sums the shards"},
				{Name: "scripts", Text: "the scripts read the new format"},
			}}
		}

		It("is addressed by name and never by position", func() {
			c, declared := def().Criterion("scripts")
			Expect(declared).To(BeTrue())
			Expect(c.Text).To(Equal("the scripts read the new format"))

			_, missing := def().Criterion("Scripts")
			Expect(missing).To(BeFalse(), "a criterion's name is compared as written")
		})
	})

	Describe("ValidateResults", func() {
		def := func() task.Def {
			return task.Def{ID: "T-9", Criteria: []task.Criterion{{Name: "gc-column", Text: "sums the shards"}}}
		}

		It("takes a result that names a criterion the task declares and says something", func() {
			Expect(task.ValidateResults(def(), []task.Result{
				{Criterion: "gc-column", Data: map[string]any{"exit": 0}},
			})).To(Succeed())
		})

		It("refuses a result naming a criterion the task does not declare", func() {
			Expect(task.ValidateResults(def(), []task.Result{
				{Criterion: "scripts", Data: map[string]any{"exit": 0}},
			})).To(MatchError(ContainSubstring("does not declare")))
		})

		It("refuses a result that says nothing, and takes one that says anything", func() {
			Expect(task.ValidateResults(def(), []task.Result{{Criterion: "gc-column"}})).
				To(MatchError(ContainSubstring("may not say nothing")))
			Expect(task.ValidateResults(def(), []task.Result{
				{Criterion: "gc-column", Data: map[string]any{"attest": "I read it"}},
			})).To(Succeed(), "a result may say anything")
			Expect(task.ValidateResults(def(), []task.Result{
				{Criterion: "gc-column", Data: map[string]any{"exit": 1}},
			})).To(Succeed(), "the gate does not judge an answer")
		})

		It("refuses two results for one criterion inside one act", func() {
			Expect(task.ValidateResults(def(), []task.Result{
				{Criterion: "gc-column", Data: map[string]any{"exit": 0}},
				{Criterion: "gc-column", Data: map[string]any{"exit": 1}},
			})).To(MatchError(ContainSubstring("which of them answered it")))
		})
	})

	Describe("CriteriaPin", func() {
		criteria := func() []task.Criterion {
			return []task.Criterion{{Name: "gc-column", Text: "the GC column sums the 32 shards", Command: "go test ./x"}}
		}

		It("ignores whitespace inside a criterion's text, since reflowing is not a change", func() {
			reflowed := []task.Criterion{{Name: "gc-column", Text: "the GC column\n  sums the 32 shards", Command: "go test ./x"}}
			Expect(task.CriteriaPin("T-9", reflowed)).To(Equal(task.CriteriaPin("T-9", criteria())))
		})

		It("moves when the obligation moves, and differs between two tasks", func() {
			reworded := []task.Criterion{{Name: "gc-column", Text: "the GC column sums the shards", Command: "go test ./x"}}
			Expect(task.CriteriaPin("T-9", reworded)).NotTo(Equal(task.CriteriaPin("T-9", criteria())))

			renamed := []task.Criterion{{Name: "gc", Text: criteria()[0].Text, Command: criteria()[0].Command}}
			Expect(task.CriteriaPin("T-9", renamed)).NotTo(Equal(task.CriteriaPin("T-9", criteria())))

			Expect(task.CriteriaPin("T-10", criteria())).NotTo(Equal(task.CriteriaPin("T-9", criteria())),
				"two tasks with identical criteria must not share a pin")
		})
	})
})

// longName is a name of n characters, for the length rules.
func longName(n int) string {
	out := make([]byte, n)
	for i := range out {
		out[i] = 'a'
	}
	return string(out)
}
