package task_test

import (
	"bytes"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// depending is a task added with one criterion and the dependencies it waits
// on, which is the least a task needs to be a node with edges.
func depending(id string, on ...string) task.Event {
	return task.AddEvent(task.Def{
		ID: id, Title: id, Dependencies: on,
		Criteria: []task.Criterion{{Name: "c", Text: "what finishing " + id + " means"}},
	}, "specs", "")
}

// drawn is the graph as one language writes it.
func drawn(b task.Board, lang task.GraphLanguage) string {
	GinkgoHelper()
	var out bytes.Buffer
	Expect(task.WriteGraph(&out, b, lang)).To(Succeed())
	return out.String()
}

// loopComments is how each language opens the comment a cycle is named in.
var loopComments = map[task.GraphLanguage]string{
	task.GraphMermaid: "  %% a dependency cycle, which no node in it can leave: ",
	task.GraphDOT:     "  // a dependency cycle, which no node in it can leave: ",
}

// loopNotes is what each of a document's cycle comments names.
func loopNotes(document, comment string) []string {
	notes := []string{}
	for line := range strings.SplitSeq(document, "\n") {
		if after, found := strings.CutPrefix(line, comment); found {
			notes = append(notes, after)
		}
	}
	return notes
}

var _ = Describe("the dependency graph", func() {
	// One board for most of these: two chains that meet, one task under way,
	// so that every status in the picture is one the board actually reports.
	var board task.Board

	BeforeEach(func() {
		board = task.Fold([]task.Event{
			depending("db-schema"),
			depending("db-backfill", "db-schema"),
			depending("api-errors"),
			depending("api-docs", "api-errors", "db-schema"),
			act("db-schema", task.Started),
		})
	})

	It("writes the whole Mermaid document", func() {
		Expect(drawn(board, task.GraphMermaid)).To(Equal(strings.Join([]string{
			"flowchart TD",
			"  %% pitmaster: 4 tasks, 3 dependencies",
			"  %% an arrow points from a task to what it waits on",
			`  n0["api-docs: blocked"]`,
			`  n1["api-errors: ready"]`,
			`  n2["db-backfill: blocked"]`,
			`  n3["db-schema: in_progress"]`,
			"  n0 --> n1",
			"  n0 --> n3",
			"  n2 --> n3",
			"",
		}, "\n")))
	})

	It("writes the whole DOT document", func() {
		Expect(drawn(board, task.GraphDOT)).To(Equal(strings.Join([]string{
			"digraph pitmaster {",
			"  // pitmaster: 4 tasks, 3 dependencies",
			"  // an arrow points from a task to what it waits on",
			"  rankdir=TB;",
			`  n0 [label="api-docs: blocked"];`,
			`  n1 [label="api-errors: ready"];`,
			`  n2 [label="db-backfill: blocked"];`,
			`  n3 [label="db-schema: in_progress"];`,
			"  n0 -> n1;",
			"  n0 -> n3;",
			"  n2 -> n3;",
			"}",
			"",
		}, "\n")))
	})

	// The nodes are numbered from a map of ids, so this is the spec that keeps
	// a map's iteration order out of the document: a graph that renumbered
	// itself between two runs is a diff on every regeneration.
	It("writes the same bytes every time", func() {
		for _, lang := range []task.GraphLanguage{task.GraphMermaid, task.GraphDOT} {
			first := drawn(board, lang)
			for range 20 {
				Expect(drawn(task.Fold([]task.Event{
					depending("api-docs", "api-errors", "db-schema"),
					depending("api-errors"),
					depending("db-backfill", "db-schema"),
					depending("db-schema"),
					act("db-schema", task.Started),
				}), lang)).To(Equal(first), "%s, folded from the events in another order", lang)
			}
		}
	})

	It("refuses a language it does not write", func() {
		var out bytes.Buffer
		Expect(task.WriteGraph(&out, board, "svg")).To(MatchError(ContainSubstring(`no graph language is called "svg"`)))
	})

	Describe("a board with nothing on it", func() {
		It("is a document that says so, in both languages", func() {
			empty := task.Fold(nil)
			Expect(drawn(empty, task.GraphMermaid)).To(Equal(
				"flowchart TD\n  %% pitmaster: 0 tasks, 0 dependencies\n  %% the board holds no task\n"))
			Expect(drawn(empty, task.GraphDOT)).To(Equal(
				"digraph pitmaster {\n  // pitmaster: 0 tasks, 0 dependencies\n" +
					"  // the board holds no task\n  rankdir=TB;\n}\n"))
		})
	})

	Describe("a node's label", func() {
		It("carries the state the board reports, in the board's own word", func() {
			drawn := drawn(task.Fold([]task.Event{
				withCriteria("S1", "suite"),
				act("S1", task.Started), act("S1", task.Closed),
				withCriteria("S2", "suite"), act("S2", task.Shipped),
				added("S3", "nobody said what finishing it means"),
			}), task.GraphMermaid)
			Expect(drawn).To(ContainSubstring(`n0["S1: done"]`))
			Expect(drawn).To(ContainSubstring(`n1["S2: shipped"]`))
			Expect(drawn).To(ContainSubstring(`n2["S3: draft"]`))
		})

		// Exactly what the board's own row for such a task reads: `unadded` in
		// the state column and `no definition` in the note beside it.
		It("says when no definition added the task, as the board does", func() {
			Expect(drawn(task.Fold([]task.Event{act("GHOST", task.Started)}), task.GraphMermaid)).
				To(ContainSubstring(`n0["GHOST: unadded, no definition"]`))
		})

		// Safe bounds a value at the width the board's columns are bounded at,
		// and ValidID caps no length at all.
		It("is bounded, as a row on the board is", func() {
			long := strings.Repeat("x", 200)
			got := drawn(task.Fold([]task.Event{depending(long)}), task.GraphMermaid)
			Expect(got).To(ContainSubstring("…"))
			Expect(got).NotTo(ContainSubstring(long))
		})
	})

	Describe("an edge to a task no definition declares", func() {
		// Such an edge is refused where it is written, so this is a log written
		// by something other than these verbs -- and it is the edge that can
		// never open, so a picture that dropped it would draw its task waiting
		// on nothing.
		// `unadded` is the whole answer here: the board holds no such task, so
		// there is no row of it to agree with and no definition to miss.
		It("draws the far node, and says the board holds no such task", func() {
			got := drawn(task.Fold([]task.Event{depending("api-docs", "BC-99")}), task.GraphMermaid)
			Expect(got).To(ContainSubstring(`n0["api-docs: blocked"]`))
			Expect(got).To(ContainSubstring(`n1["BC-99: unadded"]`))
			Expect(got).To(ContainSubstring("n0 --> n1"))
			Expect(got).To(ContainSubstring("%% pitmaster: 2 tasks, 1 dependency"))
		})
	})

	// The second dependent is one only a log written by something else can
	// hold, the removal of a task something live waits on being refused.
	Describe("a removed task", func() {
		It("is left out, and every edge to it and from it", func() {
			b := task.Fold([]task.Event{
				depending("api-docs", "db-schema", "http-api"), depending("db-schema"),
				depending("http-api", "db-schema"), depending("load-test", "http-api"),
				removed("http-api", "r"),
			})
			for _, lang := range []task.GraphLanguage{task.GraphMermaid, task.GraphDOT} {
				Expect(drawn(b, lang)).NotTo(ContainSubstring("http-api"), "%s", lang)
			}
			got := drawn(b, task.GraphMermaid)
			Expect(got).To(ContainSubstring("%% pitmaster: 3 tasks, 1 dependency\n"))
			Expect(got).To(HaveSuffix(`  n0["api-docs: blocked"]
  n1["db-schema: ready"]
  n2["load-test: blocked"]
  n0 --> n1
`))
		})
	})

	Describe("a dependency cycle", func() {
		var looped task.Board

		BeforeEach(func() {
			looped = task.Fold([]task.Event{
				depending("A", "B"),
				depending("B", "A"),
				depending("C"),
			})
		})

		It("is drawn as it stands, with every edge of it", func() {
			got := drawn(looped, task.GraphMermaid)
			Expect(got).To(ContainSubstring("n0 --> n1"))
			Expect(got).To(ContainSubstring("n1 --> n0"))
		})

		It("is named once, however many of its tasks could have reported it", func() {
			for lang, comment := range loopComments {
				Expect(loopNotes(drawn(looped, lang), comment)).To(
					Equal([]string{"n0 -> n1 -> n0"}), "%s names the one loop once, by its refs", lang)
			}
		})

		// A comment is the one place an escaper is the wrong answer, so a
		// comment carries nothing an escaper would have to answer for: an id
		// holding either language's comment opener never reaches one.
		It("names its nodes by ref, so no id reaches a comment", func() {
			nasty := task.Fold([]task.Event{
				depending("%%{init", "}%%"),
				depending("}%%", "%%{init"),
			})
			for lang, comment := range loopComments {
				got := drawn(nasty, lang)
				Expect(loopNotes(got, comment)).To(Equal([]string{"n0 -> n1 -> n0"}), "%s", lang)
				for line := range strings.SplitSeq(got, "\n") {
					if strings.HasPrefix(line, comment) {
						Expect(line).NotTo(ContainSubstring("init"), "%s let an id into a comment", lang)
					}
				}
			}
		})

		It("says nothing about a cycle on a board that holds none", func() {
			Expect(drawn(board, task.GraphMermaid)).NotTo(ContainSubstring("dependency cycle"))
		})
	})

	// A task id holds whatever is printable, whitespace-free and free of a
	// colon, which is every metacharacter both languages have, and it comes out
	// of the log -- a branch people push to. Each language gets its own
	// escaper, because a value that is safe in one is a payload in the next,
	// and each of these asserts the BYTES that go out: neither language is one
	// this program parses back, so there is no round trip to check instead.
	Describe("an id holding a character a language reserves", func() {
		It("is escaped for Mermaid's HTML set, and for the quote that ends a label", func() {
			Expect(drawn(task.Fold([]task.Event{depending(`a"b<c>&d`)}), task.GraphMermaid)).
				To(ContainSubstring(`n0["a&quot;b&lt;c&gt;&amp;d: ready"]`))
		})

		// `%%` opens a comment and `%%{...}%%` a directive, which is an
		// instruction to whatever renders the diagram rather than a label in it.
		It("is escaped for Mermaid's own set, so no id writes a directive", func() {
			got := drawn(task.Fold([]task.Event{depending(`%%{init}%%`)}), task.GraphMermaid)
			Expect(got).To(ContainSubstring(`n0["#37;#37;#123;init#125;#37;#37;: ready"]`))
			Expect(got).NotTo(ContainSubstring("%%{"), "a directive reached the document")
			Expect(strings.Count(got, "%%")).To(Equal(2), "the two comment lines, and no third")
		})

		// `#NN;` is Mermaid's own entity code, so a `#` that reached a label
		// unescaped would open one.
		It("is escaped for Mermaid's entity code, so no id writes an entity", func() {
			Expect(drawn(task.Fold([]task.Event{depending(`#9829;x`)}), task.GraphMermaid)).
				To(ContainSubstring(`n0["#35;9829;x: ready"]`))
		})

		It("is escaped for DOT, whose backslash is a substitution", func() {
			Expect(drawn(task.Fold([]task.Event{depending(`x\Ny"z`)}), task.GraphDOT)).
				To(ContainSubstring(`n0 [label="x\\Ny\"z: ready"];`))
		})

		// Checked against Graphviz 14.1.4: in a quoted label with no shape set,
		// these are literal text. They are left alone deliberately, so that a
		// writer who starts emitting `shape=record` or an HTML-like label finds
		// this spec saying what that would change (see dotText).
		It("is left alone for DOT where DOT does not act on it", func() {
			Expect(drawn(task.Fold([]task.Event{depending(`{a|b}<c>%#/*x*/`)}), task.GraphDOT)).
				To(ContainSubstring(`n0 [label="{a|b}<c>%#/*x*/: ready"];`))
		})
	})
})
