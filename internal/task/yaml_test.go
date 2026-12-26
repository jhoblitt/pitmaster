package task_test

import (
	"bytes"
	"maps"
	"slices"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// shown is the document `show <id>` writes.
func shown(b task.Board, id string) string {
	GinkgoHelper()
	var out bytes.Buffer
	Expect(task.Describe(&out, b, id)).To(Succeed())
	return out.String()
}

// spec is the document `show <id> --spec` writes.
func spec(b task.Board, id string) string {
	GinkgoHelper()
	var out bytes.Buffer
	Expect(task.WriteSpec(&out, b, id)).To(Succeed())
	return out.String()
}

// listed is the document `status --output yaml` writes.
//
// The freshness report is filled in, as the text rendering's helper fills one
// in: Render refuses a board whose freshness nothing read (freshness.go), and
// these specs are about the tasks and the counts.
func listed(b task.Board) string {
	GinkgoHelper()
	var out bytes.Buffer
	Expect(task.Render(&out, b, task.RenderOpts{
		Output:    task.OutputYAML,
		Freshness: task.Freshness{Origin: task.Origin{State: task.OriginInStep}},
	})).To(Succeed())
	return out.String()
}

// keys are a mapping's keys, in order, as a reader of the document sees them.
func keys(document string) []string {
	GinkgoHelper()
	var parsed map[string]any
	Expect(yaml.Unmarshal([]byte(document), &parsed)).To(Succeed())
	return slices.Sorted(maps.Keys(parsed))
}

// strictly decodes a document the way a definition is read back: into Def
// itself, refusing a key the definition does not declare, which is the rule the
// design states for a definition read from a file. It is the check that says
// whether a document round-trips.
func strictly(document string) (task.Def, error) {
	var def task.Def
	dec := yaml.NewDecoder(strings.NewReader(document))
	dec.KnownFields(true)
	return def, dec.Decode(&def)
}

var _ = Describe("the YAML pitmaster emits", func() {
	// The design's own example, folded from a log: V33 accepted, T-9 waiting
	// on it, started, with one of its two criteria answered against a tree.
	var board task.Board

	const (
		title   = "the schedule harness's parts-retired check, made real or withdrawn"
		command = "go test ./hack/olhsched/testdata -run TestV33Adv"
		tree    = "9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc"
	)

	BeforeEach(func() {
		board = task.Fold([]task.Event{
			withCriteria("V33", "done-enough"),
			act("V33", task.Started), act("V33", task.Closed),
			task.AddEvent(task.Def{
				ID:           "T-9",
				Title:        title,
				Tags:         map[string]string{"unit": "T", "area": "tooling"},
				Dependencies: []string{"V33"},
				Criteria: []task.Criterion{
					{Name: "gc-column", Text: "the GC column sums the 32 shards", Command: command},
					{Name: "withdrawn", Text: "if the check is withdrawn instead, README.md says so"},
				},
			}, "the specs", ""),
			act("T-9", task.Started),
			{Task: "T-9", Kind: task.Recorded, Actor: "the specs", Results: []task.Result{
				{Criterion: "gc-column", Tree: tree, Data: map[string]any{"exit": 0}},
			}},
			act("GHOST", task.Started),
		})
	})

	Describe("show", func() {
		It("emits the shape the design states, in the design's order", func() {
			Expect(shown(board, "T-9")).To(Equal(`id: T-9
title: the schedule harness's parts-retired check, made real or withdrawn
state: in_progress
tags:
  area: tooling
  unit: T
dependencies:
  - id: V33
    state: done
criteria:
  - name: gc-column
    text: the GC column sums the 32 shards
    command: go test ./hack/olhsched/testdata -run TestV33Adv
    obligation: command
    answered: true
    tree: ` + tree + `
  - name: withdrawn
    text: if the check is withdrawn instead, README.md says so
    obligation: judgment
    answered: false
claimant: specs
defined: true
`))
		})

		It("reports a removed task as removed, and the rest of it as it was", func() {
			events := []task.Event{withCriteria("V22", "c")}
			live := shown(task.Fold(events), "V22")
			Expect(live).To(ContainSubstring("state: ready\n"))
			Expect(shown(task.Fold(append(events, removed("V22", "nobody will do it"))), "V22")).
				To(Equal(strings.Replace(live, "state: ready", "state: removed", 1)))
		})

		It("reports a merge and a withdrawn acceptance, whatever state the task is in since", func() {
			events := []task.Event{withCriteria("V22", "c"), act("V22", task.Started)}
			Expect(shown(task.Fold(events), "V22")).NotTo(Or(ContainSubstring("merged"), ContainSubstring("withdrawn")))

			events = append(events, act("V22", task.Shipped), act("V22", task.Started), act("V22", task.Closed))
			Expect(shown(task.Fold(events), "V22")).To(And(ContainSubstring("\nmerged: true\n"), Not(ContainSubstring("withdrawn"))))

			events = append(events, withdrawn("V22", "it leaks: badly"))
			const said = "\nmerged: true\nacceptance_withdrawn:\n  actor: dana\n  reason: 'it leaks: badly'\n"
			Expect(shown(task.Fold(events), "V22")).To(And(ContainSubstring("state: in_progress\n"), ContainSubstring(said)))
			Expect(shown(task.Fold(append(events, act("V22", task.Stopped))), "V22")).
				To(And(ContainSubstring("state: shipped\n"), ContainSubstring(said)))
		})

		It("answers about the task the id names, whatever case it was typed in", func() {
			Expect(shown(board, "t-9")).To(Equal(shown(board, "T-9")),
				"the defined spelling is what is echoed back")

			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(board, "t-9")), &t)).To(Succeed())
			Expect(t.ID).To(Equal("T-9"), "an id that does not match the board's is a second apparent task")
		})

		It("names a dependency under the spelling its own task was defined with", func() {
			// The log keeps the edge as somebody typed it, a definition holding
			// its dependencies in the spelling they were written with. A caller
			// reading the derived document looks the id up on the board, which
			// holds the task under V33.
			mixed := task.Fold([]task.Event{
				withCriteria("V33", "suite"),
				withCriteria("T-9", "suite"),
				task.DependEvent("T-9", []string{"v33"}, "specs", ""),
			})

			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(mixed, "T-9")), &t)).To(Succeed())
			Expect(t.Dependencies).To(Equal([]task.Dependency{{ID: "V33", State: task.StatusReady}}))
			Expect(t.BlockedOn).To(Equal([]string{"V33"}))

			// --spec is the other way round, and deliberately: it is what the log
			// holds, and it is the document a definition is read back from.
			def, err := strictly(spec(mixed, "T-9"))
			Expect(err).NotTo(HaveOccurred())
			Expect(def.Dependencies).To(Equal([]string{"v33"}))
		})

		It("reports each criterion as answered or not, which is derived and not stored", func() {
			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(board, "T-9")), &t)).To(Succeed())
			Expect(t.Criteria).To(HaveLen(2))
			Expect(t.Criteria[0].Name).To(Equal("gc-column"))
			Expect(t.Criteria[0].Answered).To(BeTrue())
			Expect(t.Criteria[0].Tree).To(Equal(tree), "the one part of a result the gate understands")
			Expect(t.Criteria[1].Answered).To(BeFalse())
			Expect(t.Criteria[1].Tree).To(BeEmpty())
		})

		It("says what kind of obligation each criterion is, which the definition decides", func() {
			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(board, "T-9")), &t)).To(Succeed())
			Expect(t.Criteria[0].Kind).To(Equal(task.CommandObligation),
				"%q names a command, so a command could settle it", t.Criteria[0].Name)
			Expect(t.Criteria[1].Kind).To(Equal(task.JudgmentObligation),
				"%q names none, so nothing but somebody's judgment could ever settle it", t.Criteria[1].Name)
		})

		// The case the design cannot report and must not pretend to. A command
		// criterion answered by somebody's eye and a judgment criterion answered
		// against a tree are the two answers that would fool a reader keying on
		// the evidence, and neither moves the word: the kind is what the task
		// ASKS, and whether a command ran is in the evidence `history` prints.
		It("takes the kind from the definition and never from the answer", func() {
			const byHand = "7b1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc"
			answered := task.Fold([]task.Event{
				task.AddEvent(task.Def{
					ID: "T-9",
					Criteria: []task.Criterion{
						{Name: "gc-column", Text: "the GC column sums the 32 shards", Command: command},
						{Name: "withdrawn", Text: "if the check is withdrawn instead, README.md says so"},
					},
				}, "the specs", ""),
				act("T-9", task.Started),
				{Task: "T-9", Kind: task.Recorded, Actor: "the specs", Results: []task.Result{
					// The command criterion, attested rather than run, naming no
					// tree at all.
					{Criterion: "gc-column", Data: map[string]any{"attest": "I read the column"}},
					// The judgment criterion, answered against a tree, which a
					// hand check against code legitimately names.
					{Criterion: "withdrawn", Tree: byHand, Data: map[string]any{"exit": 0}},
				}},
			})

			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(answered, "T-9")), &t)).To(Succeed())
			Expect(t.Criteria[0].Kind).To(Equal(task.CommandObligation))
			Expect(t.Criteria[0].Answered).To(BeTrue())
			Expect(t.Criteria[0].Tree).To(BeEmpty())
			Expect(t.Criteria[1].Kind).To(Equal(task.JudgmentObligation))
			Expect(t.Criteria[1].Tree).To(Equal(byHand))

			// And the document says nothing about what answered either, the data
			// a run would be reported in being what `show` does not emit.
			Expect(shown(answered, "T-9")).NotTo(ContainSubstring("attest"))
			Expect(shown(answered, "T-9")).NotTo(ContainSubstring("exit"))
		})

		It("reports each dependency's own state, so what holds a task is on one line", func() {
			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(board, "T-9")), &t)).To(Succeed())
			Expect(t.Dependencies).To(Equal([]task.Dependency{{ID: "V33", State: task.StatusDone}}))
		})

		It("reports a task the log holds events for and no definition added", func() {
			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(board, "GHOST")), &t)).To(Succeed())
			Expect(t.ID).To(Equal("GHOST"))
			Expect(t.Defined).To(BeFalse())
			Expect(string(t.State)).To(Equal("unadded"),
				"the zero status is named rather than emitted as an empty scalar")
		})

		It("echoes an id the log holds nothing at all for, rather than an answer with no subject", func() {
			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(board, "NOPE")), &t)).To(Succeed())
			Expect(t.ID).To(Equal("NOPE"))
			Expect(t.Defined).To(BeFalse())
		})

		It("names the dependencies holding a blocked task, and only while they are the reason", func() {
			held := task.Fold([]task.Event{
				added("V33", "the prerequisite"),
				withCriteria("T-9", "suite"),
				task.DependEvent("T-9", []string{"V33"}, "the specs", ""),
			})
			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(held, "T-9")), &t)).To(Succeed())
			Expect(t.State).To(Equal(task.StatusBlocked))
			Expect(t.BlockedOn).To(Equal([]string{"V33"}))

			var started task.Task
			Expect(yaml.Unmarshal([]byte(shown(board, "T-9")), &started)).To(Succeed())
			Expect(started.BlockedOn).To(BeEmpty(), "past the start gate it no longer explains the state")
		})
	})

	Describe("the two directions", func() {
		// This is what YAML in both directions buys, and the whole reason
		// `show --spec` is useful: a planning session reads a task back in the
		// shape it writes one.
		It("spells every settable key the same going out as coming in", func() {
			Expect(keys(spec(board, "T-9"))).To(Equal(
				[]string{"criteria", "dependencies", "id", "tags", "title"}))
			Expect(keys(shown(board, "T-9"))).To(ContainElements(keys(spec(board, "T-9"))))
		})

		It("spells a criterion's settable keys the same in both", func() {
			settable := func(document string) []string {
				var parsed struct {
					Criteria []map[string]any `yaml:"criteria"`
				}
				Expect(yaml.Unmarshal([]byte(document), &parsed)).To(Succeed())
				Expect(parsed.Criteria).NotTo(BeEmpty())
				return slices.Sorted(maps.Keys(parsed.Criteria[0]))
			}
			Expect(settable(spec(board, "T-9"))).To(Equal([]string{"command", "name", "text"}))
			Expect(settable(shown(board, "T-9"))).To(ContainElements([]string{"command", "name", "text"}))

			// The derived keys are `show`'s alone: what kind of obligation a
			// criterion is, is read off the definition rather than written into
			// one, so a document carrying it is not a document `add -f` reads.
			Expect(settable(shown(board, "T-9"))).To(ContainElement("obligation"))
			Expect(settable(spec(board, "T-9"))).NotTo(ContainElement("obligation"))
		})

		It("round-trips --spec through the decoder add is, into the task the board holds", func() {
			def, err := strictly(spec(board, "T-9"))
			Expect(err).NotTo(HaveOccurred())
			held, declared := board.Def("T-9")
			Expect(declared).To(BeTrue())
			Expect(def).To(Equal(held))
		})

		It("does not round-trip show, and says which keys add would refuse", func() {
			_, err := strictly(shown(board, "T-9"))
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("state"))
			Expect(err.Error()).To(ContainSubstring("answered"))
			Expect(err.Error()).To(ContainSubstring("obligation"))
		})

		It("emits a dependency as the plain id add reads, in --spec", func() {
			Expect(spec(board, "T-9")).To(ContainSubstring("dependencies:\n  - V33\n"))
		})
	})

	Describe("status --output yaml", func() {
		It("is flat, and carries every task's own tags rather than a grouping", func() {
			var l task.Listing
			Expect(yaml.Unmarshal([]byte(listed(board)), &l)).To(Succeed())

			var ids []string
			for _, row := range l.Tasks {
				ids = append(ids, row.ID)
			}
			Expect(ids).To(Equal([]string{"GHOST", "T-9", "V33"}), "every task the log holds, in id order")
			Expect(listed(board)).NotTo(ContainSubstring("group"))

			for _, row := range l.Tasks {
				if row.ID == "T-9" {
					Expect(row.Tags).To(Equal(map[string]string{"unit": "T", "area": "tooling"}))
				}
			}
		})

		It("carries the counts, which a caller must not have to know the statuses to add up", func() {
			var l task.Listing
			Expect(yaml.Unmarshal([]byte(listed(board)), &l)).To(Succeed())
			Expect(l.Totals.Tasks).To(Equal(3))
			Expect(l.Totals.Done).To(Equal(1))
			Expect(l.Totals.InProgress).To(Equal(1))
			Expect(l.Totals.Unadded).To(Equal(1))
			Expect(l.Totals.Draft+l.Totals.Blocked+l.Totals.Ready+l.Totals.InProgress+
				l.Totals.Shipped+l.Totals.Done+l.Totals.Unadded).To(Equal(l.Totals.Tasks),
				"a board that loses a task is the failure the design refuses")
		})

		It("writes every count, the ones of nothing included", func() {
			Expect(listed(task.Fold(nil))).To(ContainSubstring(`totals:
  tasks: 0
  unadded: 0
  draft: 0
  blocked: 0
  ready: 0
  in_progress: 0
  shipped: 0
  done: 0
  forced: 0
  removed: 0
`))
		})

		It("lists a removed task as one, and counts it in a total the others leave out", func() {
			out := listed(task.Fold([]task.Event{
				withCriteria("T-9", "c"), withCriteria("V22", "c"), removed("V22", "nobody will do it"),
			}))
			Expect(out).To(ContainSubstring("  - id: V22\n    title: V22\n    state: removed\n    defined: true\n"))
			Expect(out).To(ContainSubstring(`totals:
  tasks: 1
  unadded: 0
  draft: 0
  blocked: 0
  ready: 1
  in_progress: 0
  shipped: 0
  done: 0
  forced: 0
  removed: 1
`))
		})

		It("counts a forced task once it is removed under removed alone", func() {
			var l task.Listing
			Expect(yaml.Unmarshal([]byte(listed(task.Fold([]task.Event{
				withCriteria("T-9", "c"), act("T-9", task.Forced),
				withCriteria("V22", "c"), act("V22", task.Forced), removed("V22", "nobody will do it"),
			}))), &l)).To(Succeed())
			Expect(l.Totals).To(Equal(task.Counts{Tasks: 1, Ready: 1, Forced: 1, Removed: 1}))
		})

		It("carries no bar, no legend and no picture", func() {
			out := listed(board)
			for _, glyph := range []string{
				"█", "▒", "░", "accepted",
				"merged and unaccepted", "shipped, not accepted",
			} {
				Expect(out).NotTo(ContainSubstring(glyph))
			}
		})

		// Carrying one is the decision this rendering did NOT make. The only
		// thing a row could hold is an aggregate over the task's DEFINITIONS,
		// and the absence of one would read as "every answer here was
		// demonstrated" -- the one claim pitmaster cannot make, a command
		// criterion answered by somebody's eye being indistinguishable from a
		// run (def.go, ObligationKind).
		It("says nothing about any criterion, which is show's question rather than a row's", func() {
			Expect(listed(board)).NotTo(ContainSubstring("obligation"))
			Expect(listed(board)).NotTo(ContainSubstring("criteria"))
		})

		It("spells a task's state the way show spells it", func() {
			var l task.Listing
			Expect(yaml.Unmarshal([]byte(listed(board)), &l)).To(Succeed())
			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(board, "T-9")), &t)).To(Succeed())
			for _, row := range l.Tasks {
				if row.ID == "T-9" {
					Expect(row.State).To(Equal(t.State))
				}
			}
		})
	})

	// Every value in these documents comes out of the log, and the log is a
	// branch people push to. The free-form half cannot be constrained by the
	// decoder (status.go, THE RULE), so what makes a YAML document correct is
	// the encoder's quoting -- and what would break it is neutralizing a value
	// first, which is why nothing here goes through Shown or Safe.
	Describe("what comes out of the log", func() {
		const forged = "a title: with a colon\nand a newline\x1b[2Kand an escape"

		hostile := func(title string) task.Board {
			return task.Fold([]task.Event{
				task.AddEvent(task.Def{
					ID: "T-9", Title: title, Tags: map[string]string{"unit": "T"},
					Criteria: []task.Criterion{{Name: "c", Text: title, Command: title}},
				}, "the specs", ""),
			})
		}

		It("round-trips a title carrying a colon, a newline and an escape", func() {
			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(hostile(forged), "T-9")), &t)).To(Succeed())
			Expect(t.Title).To(Equal(forged), "the document parses back to the string the log holds")
			Expect(t.Criteria[0].Text).To(Equal(forged))
			Expect(t.Criteria[0].Command).To(Equal(forged))
		})

		It("round-trips it through --spec as well, which is what add would read", func() {
			def, err := strictly(spec(hostile(forged), "T-9"))
			Expect(err).NotTo(HaveOccurred())
			Expect(def.Title).To(Equal(forged))
			Expect(def.Criteria[0].Text).To(Equal(forged))
		})

		It("round-trips it on the board a caller parses", func() {
			var l task.Listing
			Expect(yaml.Unmarshal([]byte(listed(hostile(forged))), &l)).To(Succeed())
			Expect(l.Tasks).To(HaveLen(1))
			Expect(l.Tasks[0].Title).To(Equal(forged))
		})

		It("forges no line of the document, whatever the title says", func() {
			// The title names a key of this very document and a status that is
			// not T-9's. A value emitted raw would add both.
			claim := "T-9\nstate: done\ndefined: true"
			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(hostile(claim), "T-9")), &t)).To(Succeed())
			Expect(t.Title).To(Equal(claim))
			Expect(t.State).To(Equal(task.StatusReady), "the forged state did not become the task's")
		})

		It("writes no character a terminal acts on, so the document is safe to look at", func() {
			for _, document := range []string{shown(hostile(forged), "T-9"), listed(hostile(forged))} {
				Expect(document).NotTo(ContainSubstring("\x1b"))
				Expect(document).To(ContainSubstring(`\e`), "the escape is named rather than performed")
			}
		})

		It("says what a title that is not valid UTF-8 held, and decodes back to it", func() {
			raw := "a title\xffwith a byte that is not UTF-8"
			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(hostile(raw), "T-9")), &t)).To(Succeed())
			Expect(t.Title).To(Equal(raw))
		})

		// Trojan Source. This is the one finding here that is not about output
		// being mangled but about the display being a lie: the bytes are intact
		// and the terminal DRAWS them in an order they do not have, with nothing
		// on the line to notice. See writeYAML's comment.
		Describe("a rune that reorders what a terminal draws", func() {
			const (
				override  = string(rune(0x202E))  // RIGHT-TO-LEFT OVERRIDE
				tagChar   = string(rune(0xE0041)) // a TAG character: Cf, above the BMP, invisible
				separator = string(rune(0x2028))  // LINE SEPARATOR
			)

			It("round-trips a title carrying one, a newline and a colon, and emits no raw rune", func() {
				// The case the review asks for, in the form the round-trip spec
				// above is written in.
				forged := "a title: with a colon\nand " + override + "a reordering"
				b := hostile(forged)

				for _, document := range []string{shown(b, "T-9"), spec(b, "T-9"), listed(b)} {
					Expect(document).NotTo(ContainSubstring(override),
						"the rune a terminal acts on reached the output intact")
					Expect(document).To(ContainSubstring(`\u202E`),
						"it is named by the escape a parser reads back as the rune")
				}

				var t task.Task
				Expect(yaml.Unmarshal([]byte(shown(b, "T-9")), &t)).To(Succeed())
				Expect(t.Title).To(Equal(forged), "escaping it must not cost the round-trip")
				Expect(t.Criteria[0].Text).To(Equal(forged))
				Expect(t.Criteria[0].Command).To(Equal(forged))

				def, err := strictly(spec(b, "T-9"))
				Expect(err).NotTo(HaveOccurred())
				Expect(def.Title).To(Equal(forged))

				var l task.Listing
				Expect(yaml.Unmarshal([]byte(listed(b)), &l)).To(Succeed())
				Expect(l.Tasks[0].Title).To(Equal(forged))
			})

			// The encoder escapes every rune above the BMP on its own, YAML's
			// printability admitting nothing four bytes wide, so this pins the
			// property rather than this package's mechanism -- which is the
			// point: what must hold is that no invisible rune reaches a
			// terminal, whichever layer sees to it.
			It("names one above the BMP too, with the escape that spells it", func() {
				forged := "a title" + tagChar + "with an invisible tag"
				document := shown(hostile(forged), "T-9")
				Expect(document).NotTo(ContainSubstring(tagChar))
				Expect(document).To(ContainSubstring(`\U000E0041`))

				var t task.Task
				Expect(yaml.Unmarshal([]byte(document), &t)).To(Succeed())
				Expect(t.Title).To(Equal(forged))
			})

			It("lets no line or paragraph separator through raw either", func() {
				forged := "a title" + separator + "that looks like one line"
				document := shown(hostile(forged), "T-9")
				Expect(document).NotTo(ContainSubstring(separator))

				var t task.Task
				Expect(yaml.Unmarshal([]byte(document), &t)).To(Succeed())
				Expect(t.Title).To(Equal(forged))
			})

			It("leaves a title written in a right-to-left script alone", func() {
				// Refusing these strings was the rejected option: a person
				// writing Arabic uses the script correctly, and its letters are
				// not what a terminal acts on. Only the explicit controls are.
				arabic := "\u0645\u0631\u062d\u0628\u0627"
				document := shown(hostile(arabic), "T-9")
				Expect(document).To(ContainSubstring(arabic), "the letters are printed as themselves")
				Expect(document).NotTo(ContainSubstring(`\u06`))

				var t task.Task
				Expect(yaml.Unmarshal([]byte(document), &t)).To(Succeed())
				Expect(t.Title).To(Equal(arabic))
			})
		})

		It("does not bound a value, because a bounded one would parse back as another string", func() {
			long := strings.Repeat("x", 4096)
			var t task.Task
			Expect(yaml.Unmarshal([]byte(shown(hostile(long), "T-9")), &t)).To(Succeed())
			Expect(t.Title).To(Equal(long))
			Expect(t.Title).NotTo(HaveSuffix("…"))
		})
	})
})
