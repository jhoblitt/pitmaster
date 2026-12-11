package task_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// dialect is the first consumer's config: its field label and its id
// spelling. Both are configuration, so these specs read the dialect the way
// a repository hands it over rather than the way the tool was written.
var dialect = task.GrammarConfig{
	Name:  task.GrammarMarkdownBoldField,
	Field: "Depends on:",
	ID:    `[A-Za-z]+-?[0-9]+[a-z]?`,
}

// known is the definition set every declaration below is read against. A
// range expands over the ids that exist and an unknown prerequisite is
// judged against the same set, so both need one.
var known = map[string]task.Def{
	"S0": {ID: "S0"}, "S1": {ID: "S1"}, "S2": {ID: "S2"}, "S3": {ID: "S3"},
	"V0": {ID: "V0"}, "V1": {ID: "V1"}, "V2": {ID: "V2"}, "V3": {ID: "V3"},
	"V4": {ID: "V4"}, "V5": {ID: "V5"}, "V5a": {ID: "V5a"}, "V11": {ID: "V11"},
	"WP-22": {ID: "WP-22"},
}

// nl keeps a fixture readable where a Go raw string cannot be used, because
// the fixture itself contains backticks.
const nl = "\n"

// claim builds the blocker a clean declaration of one id produces.
func claim(id string, rel task.Release) task.Blocker {
	return task.Blocker{Task: id, On: task.OpClaim, Rel: rel}
}

// declare wraps a declaration's body as the grammar hands it to Blockers.
func declare(body string) task.Declared {
	return task.Declared{
		Def: task.Def{ID: "SUBJECT"}, Dep: body, HasDep: true,
		Path: "plans/S-storage.md", DepLine: 7, HeadingLine: 5,
	}
}

var _ = Describe("the markdown-bold-field dialect", func() {
	var grammar task.Grammar

	BeforeEach(func() {
		var err error
		grammar, err = task.NewGrammar(dialect)
		Expect(err).NotTo(HaveOccurred())
	})

	DescribeTable("reads a declaration into blockers",
		func(body string, want []task.Blocker) {
			blockers, findings := grammar.Blockers(declare(body), known)
			Expect(findings).To(BeEmpty())
			Expect(blockers).To(Equal(want))
		},
		Entry("nothing", "nothing.", nil),
		Entry("one id", "S0.", []task.Blocker{claim("S0", task.ReleaseDone)}),
		Entry("a comma-separated list", "S0, S1.", []task.Blocker{
			claim("S0", task.ReleaseDone), claim("S1", task.ReleaseDone),
		}),
		Entry("`and` as the separator", "S0 and S1.", []task.Blocker{
			claim("S0", task.ReleaseDone), claim("S1", task.ReleaseDone),
		}),
		Entry("a merged release", "S0 merged.", []task.Blocker{claim("S0", task.ReleaseMerged)}),
		Entry("a release per id", "S0, S1 merged and S3.", []task.Blocker{
			claim("S0", task.ReleaseDone), claim("S1", task.ReleaseMerged), claim("S3", task.ReleaseDone),
		}),
		Entry("every task", "*.", []task.Blocker{claim("*", task.ReleaseDone)}),
		Entry("a range, over the ids that exist", "V0 to V3.", []task.Blocker{
			claim("V0", task.ReleaseDone), claim("V1", task.ReleaseDone),
			claim("V2", task.ReleaseDone), claim("V3", task.ReleaseDone),
		}),
		// A range expands over the ids that exist, not over the integers: a
		// task split after the range was written adds a lettered id that an
		// arithmetic expansion would miss.
		Entry("a range reaching a split task's lettered id", "V3 to V5.", []task.Blocker{
			claim("V3", task.ReleaseDone), claim("V4", task.ReleaseDone),
			claim("V5", task.ReleaseDone), claim("V5a", task.ReleaseDone),
		}),
		Entry("a merged range", "V0 to V1 merged.", []task.Blocker{
			claim("V0", task.ReleaseMerged), claim("V1", task.ReleaseMerged),
		}),
		Entry("an id spelled with a hyphen", "WP-22.", []task.Blocker{claim("WP-22", task.ReleaseDone)}),
		Entry("no trailing punctuation", "S0 and S1", []task.Blocker{
			claim("S0", task.ReleaseDone), claim("S1", task.ReleaseDone),
		}),
	)

	DescribeTable("discards a rationale and keeps the ids before it",
		func(body string) {
			blockers, findings := grammar.Blockers(declare(body), known)
			Expect(findings).To(BeEmpty())
			Expect(blockers).To(Equal([]task.Blocker{
				claim("S0", task.ReleaseDone), claim("S1", task.ReleaseDone),
			}))
		},
		Entry("a semicolon", "S0, S1; the order is the hot-file order."),
		Entry("a colon", "S0, S1: the order is the hot-file order."),
		Entry("a parenthesis", "S0, S1 (the hot-file order)."),
		Entry("a sentence break", "S0, S1. The order is the hot-file order."),
		Entry("`which`", "S0, S1 which land together."),
		Entry("`whose`", "S0, S1 whose order is the hot-file order."),
		Entry("`since`", "S0, S1 since the order is the hot-file order."),
		Entry("`because`", "S0, S1 because the order is the hot-file order."),
		Entry("`so`", "S0, S1 so the order holds."),
		Entry("`as`", "S0, S1 as the order holds."),
		Entry("`for`", "S0, S1 for the hot-file order."),
		Entry("`after`", "S0, S1 after the hot-file order lands."),
		Entry("`once`", "S0, S1 once the hot-file order lands."),
	)

	// The safety rule. Measured over the first consumer's 263 real
	// declarations, 35 name an id only in the rationale, and narrowing such a
	// line to its head drops an edge that nothing downstream can reveal.
	DescribeTable("flags a declaration whose rationale names an id the list does not, and takes no blockers from it",
		func(body string, named ...string) {
			blockers, findings := grammar.Blockers(declare(body), known)
			Expect(blockers).To(BeEmpty(), "a flagged declaration must leave the task held")
			Expect(findings).To(HaveLen(1))
			Expect(findings[0].Kind).To(Equal(task.FindingFlagged))
			Expect(findings[0].Task).To(Equal("SUBJECT"))
			Expect(findings[0].Loc).To(Equal("plans/S-storage.md:7"))
			for _, id := range named {
				Expect(findings[0].Msg).To(ContainSubstring(id))
			}
		},
		Entry("the measured shape", "S0, which lands before S2 and S3.", "S2", "S3"),
		Entry("after a semicolon", "S0; S1 and V11 by the hot-file order.", "S1", "V11"),
		Entry("after a parenthesis", "S0 (V11 too).", "V11"),
		Entry("after a sentence break", "S0. V11 matters as well.", "V11"),
		Entry("a declaration that names nothing", "nothing; S1 is close.", "S1"),
	)

	It("does not flag a rationale that only repeats an id the list names", func() {
		blockers, findings := grammar.Blockers(declare("S0, S1; S1 lands first."), known)
		Expect(findings).To(BeEmpty())
		Expect(blockers).To(HaveLen(2))
	})

	It("does not flag a rationale naming an id a range already expanded to", func() {
		blockers, findings := grammar.Blockers(declare("V0 to V3; V2 is the one that matters."), known)
		Expect(findings).To(BeEmpty())
		Expect(blockers).To(HaveLen(4))
	})

	DescribeTable("reports a declaration it cannot read and takes no blockers from it",
		func(body string) {
			blockers, findings := grammar.Blockers(declare(body), known)
			Expect(blockers).To(BeEmpty())
			Expect(findings).To(HaveLen(1))
			Expect(findings[0].Kind).To(Equal(task.FindingUnparsed))
			Expect(findings[0].Task).To(Equal("SUBJECT"))
		},
		Entry("a positional quantifier", "every task above."),
		Entry("a quantifier over units", "every task of every unit."),
		Entry("a pull-request part before any id", "(a) nothing; (b) S0 to S3."),
		Entry("a possessive", "V's versioned writes (V7a, V11), S0."),
		Entry("an external branch", "the schedule harness merged."),
		Entry("a range that reads backwards", "V3 to V0."),
		Entry("a range across two numberings", "S0 to V3."),
		Entry("a range over a lettered id", "V5a to V11."),
		Entry("an empty declaration", ""),
		Entry("one unreadable element among readable ones", "S0, the schedule harness, S1."),
	)

	It("reports a prerequisite no definition declares and still holds the task", func() {
		blockers, findings := grammar.Blockers(declare("S0, S99."), known)
		Expect(blockers).To(Equal([]task.Blocker{
			claim("S0", task.ReleaseDone), claim("S99", task.ReleaseDone),
		}), "an unresolvable blocker holds the task; dropping it would release it")
		Expect(findings).To(HaveLen(1))
		Expect(findings[0].Kind).To(Equal(task.FindingUnknown))
		Expect(findings[0].Msg).To(ContainSubstring("S99"))
	})

	It("reports a range endpoint no definition declares", func() {
		_, findings := grammar.Blockers(declare("V0 to V99."), known)
		Expect(findings).To(HaveLen(1))
		Expect(findings[0].Kind).To(Equal(task.FindingUnknown))
		Expect(findings[0].Msg).To(ContainSubstring("V99"))
	})

	It("flags a definition carrying no declaration at all", func() {
		dec := declare("")
		dec.HasDep = false
		blockers, findings := grammar.Blockers(dec, known)
		Expect(blockers).To(BeEmpty())
		Expect(findings).To(HaveLen(1))
		Expect(findings[0].Kind).To(Equal(task.FindingFlagged))
		Expect(findings[0].Loc).To(Equal("plans/S-storage.md:5"), "a missing field is located at the heading")
	})

	DescribeTable("refuses a dialect it cannot be built from",
		func(mutate func(*task.GrammarConfig), want string) {
			cfg := dialect
			mutate(&cfg)
			_, err := task.NewGrammar(cfg)
			Expect(err).To(MatchError(ContainSubstring(want)))
		},
		Entry("no field label", func(c *task.GrammarConfig) { c.Field = "  " }, "grammar.field"),
		Entry("no id pattern", func(c *task.GrammarConfig) { c.ID = "" }, "grammar.id"),
		Entry("an id pattern that does not compile", func(c *task.GrammarConfig) { c.ID = "[" }, "grammar.id"),
		Entry("a dialect that does not exist", func(c *task.GrammarConfig) { c.Name = "ini-sections" }, "grammar.name"),
	)

	Describe("Read", func() {
		It("takes the definitions and ignores the prose headings", func() {
			src := task.Source{Path: "plans/T-gate-tooling.md", Data: []byte(
				"# Phase 2 unit T: gate tooling\n\n" +
					"## Scope\n\nProse.\n\n" +
					"### Round 8: the plan after the cuts\n\nProse too.\n\n" +
					"### Task WP-22: the selection in Go\n\n" +
					"- **Depends on:** nothing. **PR:** one.\n")}
			declared, findings := grammar.Read(src)
			Expect(findings).To(BeEmpty())
			Expect(declared).To(HaveLen(1))
			Expect(declared[0].Def).To(Equal(task.Def{
				ID: "WP-22", Title: "the selection in Go", Unit: "T",
				Heading: "Task WP-22: the selection in Go",
			}))
			Expect(declared[0].Dep).To(Equal("nothing."))
			Expect(declared[0].HasDep).To(BeTrue())
		})

		It("joins a declaration's continuation lines before reading it", func() {
			src := task.Source{Path: "plans/V-versioning.md", Data: []byte(
				"### Task V9: a declaration that wraps\n\n" +
					"- **Depends on:** V0, V1, V2,\n" +
					"  V3 and V11. **PR:** one. **Brief:** about 40 lines.\n")}
			declared, _ := grammar.Read(src)
			Expect(declared).To(HaveLen(1))
			Expect(declared[0].Dep).To(Equal("V0, V1, V2, V3 and V11."))
		})

		It("finds the field when it is not the first on its list item", func() {
			src := task.Source{Path: "plans/S-storage.md", Data: []byte(
				"### Task S7: a crowded item\n\n" +
					"- **Consumes:** S0's output. **Depends on:** S1. **PR:** one.\n")}
			declared, _ := grammar.Read(src)
			Expect(declared).To(HaveLen(1))
			Expect(declared[0].Dep).To(Equal("S1."))
		})

		It("keeps a field under a nested heading with the definition above it", func() {
			src := task.Source{Path: "plans/T-gate-tooling.md", Data: []byte(
				"### Task T-1: the split\n\n#### Notes\n\n" +
					"- **Depends on:** WP-22. **PR:** one.\n")}
			declared, _ := grammar.Read(src)
			Expect(declared).To(HaveLen(1))
			Expect(declared[0].Def.ID).To(Equal("T-1"))
			Expect(declared[0].Dep).To(Equal("WP-22."))
		})

		It("skips a fenced code block, whose comments read as headings", func() {
			src := task.Source{Path: "plans/S-storage.md", Data: []byte(
				"### Task S2: a definition with a sample in it" + nl + nl +
					"```yaml" + nl +
					"# Task S99: not a definition" + nl +
					"plans:" + nl +
					"  - \"*.md\"" + nl +
					"```" + nl + nl +
					"- **Depends on:** S0. **PR:** one." + nl)}
			declared, _ := grammar.Read(src)
			Expect(declared).To(HaveLen(1))
			Expect(declared[0].Def.ID).To(Equal("S2"))
			Expect(declared[0].Dep).To(Equal("S0."), "the sample neither closed the definition nor opened one")
		})

		It("does not continue a declaration across a fenced block", func() {
			src := task.Source{Path: "plans/S-storage.md", Data: []byte(
				"### Task S2: a declaration a sample follows" + nl + nl +
					"- **Depends on:** S0." + nl + "```" + nl + "S1 and S3" + nl + "```" + nl)}
			declared, _ := grammar.Read(src)
			Expect(declared).To(HaveLen(1))
			Expect(declared[0].Dep).To(Equal("S0."))
		})

		It("reports no declaration for a definition that carries none", func() {
			src := task.Source{Path: "plans/V-versioning.md", Data: []byte(
				"### Task V12: no declaration\n\n- **Layer:** versioning. **PR:** one.\n")}
			declared, _ := grammar.Read(src)
			Expect(declared).To(HaveLen(1))
			Expect(declared[0].HasDep).To(BeFalse())
		})

		DescribeTable("takes the unit from the file and never from the id's prefix",
			func(p, want string) {
				src := task.Source{Path: p, Data: []byte("### Task WP-22: a task\n\n- **Depends on:** nothing.\n")}
				declared, _ := grammar.Read(src)
				Expect(declared).To(HaveLen(1))
				Expect(declared[0].Def.Unit).To(Equal(want))
			},
			Entry("a hyphenated unit file", "docs/plans/T-gate-tooling.md", "T"),
			Entry("a two-letter unit", "docs/plans/WP-write-path.md", "WP"),
			Entry("a file name with no hyphen", "docs/plans/storage.md", "storage"),
		)
	})
})
