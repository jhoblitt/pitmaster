package task_test

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// The migration's specs. The first consumer's counts -- 264 headings, 180 hand
// records marking a task done, 179 tasks closed, 57 of them corroborated, 79
// ids with no record -- are that repository's own and its files are not in
// this one, so the fixtures below pin the RULES those counts came out of, as
// def_test.go's do. The two numbers that are a rule rather than a count are
// pinned with the real data that produced them: `V12b-p`, the one hand record
// whose id no grammar spells, which is the whole of the difference between 180
// and 179; and the real ledger lines that do and do not corroborate a merge.

// treeWith writes a directory of files, naming subdirectories with a slash.
func treeWith(files map[string]string) string {
	dir := GinkgoT().TempDir()
	for name, body := range files {
		full := filepath.Join(dir, name)
		Expect(os.MkdirAll(filepath.Dir(full), 0o750)).To(Succeed())
		Expect(os.WriteFile(full, []byte(body), 0o600)).To(Succeed())
	}
	return dir
}

// fileWith writes one file into a directory of its own and returns its path.
func fileWith(name, body string) string {
	return filepath.Join(treeWith(map[string]string{name: body}), name)
}

// seedPlanDir is where planRepo commits the plan files, as a path from the
// repository root, which is how the migration is given one.
const seedPlanDir = "plans"

// planRepo commits a directory of plan files into a repository of its own.
//
// A fixture has to be committed because the seed reads a ref and never the
// working tree: against a checkout 209 commits behind, the working-tree read
// this replaced seeded 194 definitions where the ref held 264.
func planRepo(files map[string]string) string {
	tree := make(map[string]string, len(files))
	for name, body := range files {
		tree[path.Join(seedPlanDir, name)] = body
	}
	dir := treeWith(tree)
	runGit(dir, "init", "-q", "-b", "main")
	runGit(dir, "add", "-A")
	runGit(dir, "commit", "-q", "-m", "the plans the migration seeds from")
	return dir
}

// seed is SeedDefs over a committed plan directory, at the ref holding it.
func seed(files map[string]string) ([]task.Def, []task.Finding, error) {
	return task.SeedDefs(planRepo(files), "main", seedPlanDir)
}

// heading renders a definition in the first consumer's shape, which is what
// the migration reads.
func heading(id, title, deps string) string {
	return "### Task " + id + ": " + title + "\n\n- **Depends on:** " + deps + " **PR:** one.\n\n"
}

// byID indexes seeded definitions, so a spec can ask about one.
func byID(defs []task.Def) map[string]task.Def {
	out := make(map[string]task.Def, len(defs))
	for _, d := range defs {
		out[d.ID] = d
	}
	return out
}

// ids lists the ids of seeded definitions, in the order they were returned.
func ids(defs []task.Def) []string {
	out := make([]string, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.ID)
	}
	return out
}

// tasksOf lists the tasks the events name, in the order they were returned.
func tasksOf(events []task.Event) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, e.Task)
	}
	return out
}

// reasonFor is the Reason of the one event naming a task.
func reasonFor(events []task.Event, id string) string {
	for _, e := range events {
		if e.Task == id {
			return e.Reason
		}
	}
	return ""
}

// refusalKinds collects the kinds of every refusal the claim gate raises.
func refusalKinds(refusals []task.Refusal) []task.RefusalKind {
	out := make([]task.RefusalKind, 0, len(refusals))
	for _, r := range refusals {
		out = append(out, r.Kind)
	}
	return out
}

var _ = Describe("SeedDefs", func() {
	var (
		defs     []task.Def
		findings []task.Finding
		repo     string
	)

	BeforeEach(func() {
		// The fixture every spec that does not write its own reads: a prose
		// heading, a section heading the dialect must not read as a
		// definition, a wrapped declaration, and a range.
		versioning := "# Phase 2 unit V: versioning\n\n## Tasks\n\n" +
			heading("V3b", "the OLH methods", "nothing.") +
			heading("V20", "the first of the numbering", "nothing.") +
			heading("V21", "the second", "nothing.") +
			"### Task V22: versioned writes\n\n" +
			"- **Depends on:** V3b, F10 merged.\n  **PR:** one.\n\n" +
			heading("V23", "the versioned listing", "V20 to V22, which the owner settled.")

		repo = planRepo(map[string]string{
			"V-versioning.md":                 versioning,
			"F-floor.md":                      heading("F10", "the goldens at v19.2.7", "nothing."),
			"notes.txt":                       heading("S8", "not a plan file", "nothing."),
			"research/research-versioning.md": heading("V99", "a research note's heading", "nothing."),
		})
		var err error
		defs, findings, err = task.SeedDefs(repo, "main", seedPlanDir)
		Expect(err).NotTo(HaveOccurred())
	})

	It("seeds one definition per heading, in the ids' order", func() {
		Expect(ids(defs)).To(Equal([]string{"F10", "V20", "V21", "V22", "V23", "V3b"}))
	})

	It("seeds the blockers the declaration names", func() {
		Expect(byID(defs)["V22"].Blockers).To(ConsistOf(
			task.Blocker{Task: "V3b", On: task.OpClaim, Rel: task.ReleaseDone},
			task.Blocker{Task: "F10", On: task.OpClaim, Rel: task.ReleaseMerged},
		))
	})

	It("expands a range over the ids that exist", func() {
		// Every range is expanded to explicit ids, because a range means
		// nothing once one of its endpoints becomes two tasks.
		Expect(byID(defs)["V23"].Blockers).To(ConsistOf(
			task.Blocker{Task: "V20", On: task.OpClaim, Rel: task.ReleaseDone},
			task.Blocker{Task: "V21", On: task.OpClaim, Rel: task.ReleaseDone},
			task.Blocker{Task: "V22", On: task.OpClaim, Rel: task.ReleaseDone},
		))
	})

	It("seeds no criteria at all", func() {
		for _, def := range defs {
			Expect(def.Criteria).To(BeEmpty(), "%s was seeded with criteria", def.ID)
		}
	})

	It("leaves every seeded task a draft, and the claim gate refusing it", func() {
		// The whole point of seeding no criteria: a migration that could make
		// a task startable could start one, and nobody has written down what
		// finishing any of these means.
		seeded := byID(defs)
		g, _, err := task.BuildGraph(seeded, findings)
		Expect(err).NotTo(HaveOccurred())
		st := task.Fold([]task.Event{
			{Task: "F10", Kind: task.Registered, Actor: "specs"},
			{Task: "V22", Kind: task.Registered, Actor: "specs"},
		})
		Expect(g.Refine("F10", st)).To(Equal(task.StatusDraft), "F10 waits on nothing")
		Expect(g.Refine("V22", st)).To(Equal(task.StatusDraft))
		Expect(refusalKinds(task.ClaimRefusals(g, seeded, st, "F10"))).To(ContainElement(task.RefusalCriteria))
	})

	It("reads only the plan files in the directory it is given", func() {
		Expect(ids(defs)).NotTo(ContainElement("S8"), "notes.txt is not a plan file")
		Expect(ids(defs)).NotTo(ContainElement("V99"), "a subdirectory holds research, not definitions")
	})

	It("takes a definition's unit from its file", func() {
		Expect(byID(defs)["F10"].Unit).To(Equal("F"))
		Expect(byID(defs)["V3b"].Unit).To(Equal("V"))
	})

	DescribeTable("spells every id shape the first consumer really uses",
		func(id string) {
			seeded, _, err := seed(map[string]string{
				"T-gate-tooling.md": heading(id, "a real id shape", "nothing."),
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(ids(seeded)).To(Equal([]string{id}))
		},
		Entry("a unit letter and digits", "F10"),
		Entry("a lettered suffix", "V3b"),
		Entry("a two-letter unit with a hyphen", "WP-31"),
		Entry("one letter with a hyphen", "T-6"),
		Entry("two letters with a hyphen", "BC-22"),
		Entry("two letters with no hyphen", "CL4"),
		// The one id whose suffix is a word. An id the pattern cannot spell is
		// a heading the dialect reads as prose and never seeds, which is the
		// one way the migration loses a definition in silence.
		Entry("a suffix that is a word", "T-gate"),
	)

	It("leaves an id that already has a definition alone, and reports the second", func() {
		seeded, found, err := seed(map[string]string{
			"A-first.md":  heading("V3b", "the definition that stands", "nothing."),
			"Z-second.md": heading("V3b", "the one that does not overwrite it", "F10."),
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(seeded).To(HaveLen(1))
		Expect(seeded[0].Title).To(Equal("the definition that stands"))
		Expect(seeded[0].Blockers).To(BeEmpty(), "the second definition's blockers are not taken either")
		Expect(found).To(HaveLen(1))
		Expect(found[0].Kind).To(Equal(task.FindingDuplicate))
		Expect(found[0].Task).To(Equal("V3b"))
		// A path from the repository root, exactly: the locations reach a
		// published log and a reviewer's report, so they name the files the
		// way the repository does and not the way one checkout happens to.
		Expect(found[0].Loc).To(Equal(seedPlanDir + "/Z-second.md:1"))
		Expect(found[0].Msg).To(ContainSubstring(seedPlanDir + "/A-first.md:1"))
	})

	It("carries the grammar's findings through, so a flagged task is held", func() {
		// A rationale naming an id the list does not yields no blockers at
		// all (markdown.go, Blockers), and the graph has to hold such a task:
		// seeding it as though its declaration had been read would be the one
		// failure nothing downstream can detect.
		seeded, found, err := seed(map[string]string{
			"V-versioning.md": heading("V22", "the flagged one", "V3b, which lands with F10.") +
				heading("V3b", "the base", "nothing.") +
				heading("F10", "the goldens", "nothing."),
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(byID(seeded)["V22"].Blockers).To(BeEmpty())
		Expect(found).To(ContainElement(HaveField("Kind", task.FindingFlagged)))

		g, _, err := task.BuildGraph(byID(seeded), found)
		Expect(err).NotTo(HaveOccurred())
		Expect(g.Incomplete("V22")).To(BeTrue())
	})

	It("refuses a directory that holds no definition", func() {
		_, _, err := seed(map[string]string{
			"00-index.md": "# Phase 2\n\n## Order\n\nProse, and no definition.\n",
		})
		Expect(err).To(MatchError(ContainSubstring("nothing to seed")))
	})

	It("refuses a plan directory the ref does not hold", func() {
		_, _, err := task.SeedDefs(repo, "main", "no-such-directory")
		Expect(err).To(MatchError(ContainSubstring("plan directory no-such-directory")))
		Expect(err).To(MatchError(ContainSubstring("main")))
	})

	It("refuses a ref the repository does not hold", func() {
		_, _, err := task.SeedDefs(repo, "origin/main", seedPlanDir)
		Expect(err).To(MatchError(ContainSubstring("plan directory")))
	})

	It("refuses a plan directory given as an absolute path", func() {
		// The path is read out of a tree, so it is a path from the repository
		// root; an absolute one would reach a filesystem nothing here reads.
		_, _, err := task.SeedDefs(repo, "main", filepath.Join(repo, seedPlanDir))
		Expect(err).To(MatchError(ContainSubstring("absolute")))
	})

	Describe("reading the ref and not the working tree", func() {
		// The defect this replaced, measured on the first consumer on
		// 2026-12-11: a clone 209 commits behind origin/main seeded 194
		// definitions where the ref held 264, with no error. What is seeded
		// here is what every later verb reads definitions for, so a seed from
		// the working tree registers a board the rest of the tool has not got.
		It("seeds a definition the ref holds and the working tree has lost", func() {
			Expect(os.Remove(filepath.Join(repo, seedPlanDir, "F-floor.md"))).To(Succeed())

			got, _, err := task.SeedDefs(repo, "main", seedPlanDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(ids(got)).To(Equal(ids(defs)), "the seed moved with the working tree")
			Expect(ids(got)).To(ContainElement("F10"))
		})

		It("seeds nothing from a plan file the working tree holds and the ref does not", func() {
			Expect(os.WriteFile(filepath.Join(repo, seedPlanDir, "X-uncommitted.md"),
				[]byte(heading("X9", "written but never committed", "nothing.")), 0o600)).To(Succeed())

			got, _, err := task.SeedDefs(repo, "main", seedPlanDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(ids(got)).To(Equal(ids(defs)), "the seed moved with the working tree")
			Expect(ids(got)).NotTo(ContainElement("X9"))
		})

		It("seeds the tree of the ref it is given, and not of another", func() {
			runGit(repo, "checkout", "-q", "-b", "later")
			Expect(os.WriteFile(filepath.Join(repo, seedPlanDir, "T-gate-tooling.md"),
				[]byte(heading("T-gate", "committed only on later", "nothing.")), 0o600)).To(Succeed())
			runGit(repo, "add", "-A")
			runGit(repo, "commit", "-q", "-m", "one more unit")

			onMain, _, err := task.SeedDefs(repo, "main", seedPlanDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(ids(onMain)).NotTo(ContainElement("T-gate"))

			onLater, _, err := task.SeedDefs(repo, "later", seedPlanDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(ids(onLater)).To(ContainElement("T-gate"))
		})
	})
})

var _ = Describe("Backfill", func() {
	// hand is the hand-kept file in its real shape, header and all: the
	// format, the trailing comment the first consumer records the basis of a
	// close in, and the rule that the last line for a task wins, are the
	// file's own words.
	const hand = "# Phase 2 task states for tools/phase2_bar.py: \"<ID> done|busy\", the last line per task wins.\n" +
		"# done = merged; busy = dispatched, in review, or open as a PR. No line = waiting.\n" +
		"F10 done  # F-floor/progress.md:2\n" +
		"V3b done  # F-floor/progress.md:3\n" +
		"CL4 busy\n" +
		"V22 busy\n" +
		"S5 done\n" +
		"V22 done\n" +
		"S5 busy\n"

	// ledgers hold one line that corroborates F10 and nothing that
	// corroborates V3b.
	const ledgers = "# SDD ledger\n" +
		"- Task F10: MERGED #283 at 65a21c3 (merge_gate all ok on 0df4523; CI 7/7).\n" +
		"- V3b: override_check PASS (merged tree 0052b8c onto 386cd7f); draft PR #330 opened (89 words).\n"

	// backfill is Backfill over one hand file and one ledger.
	backfill := func(records string) ([]task.Event, error) {
		return task.Backfill(fileWith("phase2-state.txt", records), treeWith(map[string]string{
			"F-floor/progress.md": ledgers,
		}))
	}

	var (
		events   []task.Event
		handPath string
	)

	BeforeEach(func() {
		handPath = fileWith("phase2-state.txt", hand)
		var err error
		events, err = task.Backfill(handPath, treeWith(map[string]string{
			"F-floor/progress.md": ledgers,
		}))
		Expect(err).NotTo(HaveOccurred())
	})

	It("closes every task the hand file marks done, in the ids' order", func() {
		// Every one of them, corroborated or not. Closing the corroborated
		// ones and leaving the rest somewhere else is what made the old bar
		// read 57 of 264 and list finished tasks as startable.
		Expect(tasksOf(events)).To(Equal([]string{"F10", "V22", "V3b"}))
		for _, e := range events {
			Expect(e.Kind).To(Equal(task.ClosedAtAdoption))
		}
	})

	It("takes the last record for a task", func() {
		Expect(tasksOf(events)).To(ContainElement("V22"), "V22 reads busy and then done")
		Expect(tasksOf(events)).NotTo(ContainElement("S5"), "S5 reads done and then busy")
	})

	It("closes nothing for a task the hand file marks busy", func() {
		// Work in flight. A claim invented here would name an actor who never
		// claimed it.
		Expect(tasksOf(events)).NotTo(ContainElement("CL4"))
	})

	Describe("a record it cannot read", func() {
		// Measured on the first consumer on 2026-12-11: its 142-row file
		// carries a trailing comment on every row, the whole-line comment rule
		// read all 142 as unreadable, and the dry run reported 0 closes and 0
		// errors against the 12 the same rows really hold. A file 100%
		// unreadable was indistinguishable from a file saying nothing had
		// finished, which is why every defect here is now a refusal to run.

		It("reads a record carrying a trailing comment, and does not report a silent zero", func() {
			// The file the first consumer actually keeps: every row carries
			// the ledger line the close was read from.
			commented := "# the header\n" +
				"F10 done  # F-floor/progress.md:2\n" +
				"V3b done  # F-floor/progress.md:3\n" +
				"CL4 busy  # dispatched, no completion line\n"

			got, err := backfill(commented)
			Expect(err).NotTo(HaveOccurred())
			Expect(tasksOf(got)).To(Equal([]string{"F10", "V3b"}))

			// The same rows with the comments stripped, which is what the
			// owner had to do to get a non-zero count out of the old rule.
			stripped, err := backfill("# the header\nF10 done\nV3b done\nCL4 busy\n")
			Expect(err).NotTo(HaveOccurred())
			Expect(tasksOf(got)).To(Equal(tasksOf(stripped)),
				"stripping the comments changed what the file says")
		})

		It("refuses a record whose id no grammar spells, naming the file and the line", func() {
			// `V12b-p` is real, and it is the whole of the difference between
			// the 180 records the first consumer's file marks done and the 179
			// tasks the migration closes. One check stands between a typo here
			// and a permanent, undeletable close of a task nobody has.
			handFile := fileWith("phase2-state.txt", "# the header\nF10 done\nV12b-p done\n")
			_, err := task.Backfill(handFile, treeWith(map[string]string{"F-floor/progress.md": ledgers}))
			Expect(err).To(MatchError(ContainSubstring(handFile + ":3")))
			Expect(err).To(MatchError(ContainSubstring("V12b-p")))
		})

		DescribeTable("refuses a line that is not a record, naming the line",
			func(line, expected string) {
				// Line 2 in every case, so the assertion is on the number and
				// not on where the fixture happens to put the row.
				handFile := fileWith("phase2-state.txt", "# the header\n"+line+"\nV3b done\n")
				_, err := task.Backfill(handFile, treeWith(map[string]string{"F-floor/progress.md": ledgers}))
				Expect(err).To(MatchError(ContainSubstring(handFile + ":2")))
				Expect(err).To(MatchError(ContainSubstring(expected)))
			},
			Entry("an id and no state", "F10", "F10"),
			Entry("a word after the state", "V3b done please", "V3b done please"),
			// The comment does not excuse the rest of the line: what is left
			// after the cut still has to be an id and a state.
			Entry("a word after the state and then a comment",
				"V3b done please  # read from the ledger", "V3b done please"),
			Entry("a state this file's vocabulary does not have", "V22 finished", "finished"),
		)

		It("still reads a whole line of comment as a comment", func() {
			// The file's header is four such lines, and a row commented out
			// while work moved is the ordinary way one is withdrawn.
			got, err := backfill("# the header\n#V22 done\n   # F10 done\nV3b done\n")
			Expect(err).NotTo(HaveOccurred())
			Expect(tasksOf(got)).To(Equal([]string{"V3b"}))
		})

		It("needs no space before a comment mark", func() {
			// The mark cannot be part of an id this grammar spells or of
			// either state, so the cut cannot eat a record it meant to keep.
			got, err := backfill("V22 done#F-floor/progress.md:2\n")
			Expect(err).NotTo(HaveOccurred())
			Expect(tasksOf(got)).To(Equal([]string{"V22"}))
		})

		It("closes nothing when one line of the file cannot be read", func() {
			// The one property the old rule did not have: a file with an
			// unreadable line writes no event at all, so there is no run that
			// closed some of what the file says and reported the rest as a
			// warning nothing acts on.
			got, err := backfill("F10 done\nV3b done please\nV22 done\n")
			Expect(err).To(HaveOccurred())
			Expect(got).To(BeEmpty())
		})
	})

	It("names the ledger line that corroborates a close", func() {
		Expect(reasonFor(events, "F10")).To(ContainSubstring("F-floor/progress.md:2"))
		Expect(reasonFor(events, "F10")).To(ContainSubstring("records the merged pull request"))
		Expect(reasonFor(events, "F10")).To(ContainSubstring(handPath + ":3"))
	})

	It("says so where no ledger line corroborates a close", func() {
		// The sentence is the difference between a corroborated close and an
		// uncorroborated one, and it is the whole difference: both are closed.
		Expect(reasonFor(events, "V3b")).To(ContainSubstring("no ledger line records a merged pull request"))
		Expect(reasonFor(events, "V3b")).To(ContainSubstring(handPath + ":4"))
	})

	It("records no evidence and pins no definition", func() {
		// A ClosedAtAdoption event answered no criteria (status.go,
		// UnwitnessedClose). A ledger line recorded as a Result would dress a
		// record of a merge up as a checked obligation, and a hash would pin a
		// definition these records were never made against.
		for _, e := range events {
			Expect(e.Evidence).To(BeEmpty())
			Expect(e.DefHash).To(BeEmpty())
			Expect(e.Actor).To(Equal(task.MigrationActor))
		}
	})

	It("writes no other kind of event", func() {
		// Sync is the only writer of Shipped, a ClosedAtAdoption event folds a
		// task the log never registered straight to done, and the adoption
		// boundary names a commit no hand record carries.
		for _, e := range events {
			Expect(e.Kind).NotTo(BeElementOf(task.Shipped, task.Registered, task.Adoption, task.Done))
		}
	})

	It("folds to a board of accepted tasks", func() {
		st := task.Fold(events)
		Expect(st["F10"].Status).To(Equal(task.StatusDone))
		Expect(st["V3b"].Status).To(Equal(task.StatusDone), "an uncorroborated close is a close")
		Expect(st).NotTo(HaveKey("CL4"))
	})

	DescribeTable("corroborates a merge, or does not",
		func(line string, corroborated bool) {
			got, err := task.Backfill(
				fileWith("phase2-state.txt", "F10 done\n"),
				treeWith(map[string]string{"F-floor/progress.md": line + "\n"}),
			)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(HaveLen(1), "the task is closed whether or not the line corroborates it")
			Expect(strings.Contains(got[0].Reason, "records the merged pull request")).To(Equal(corroborated),
				"the reason reads %q", got[0].Reason)
		},
		// Real lines, from the first consumer's ledgers.
		Entry("the ledgers' own form", "- Task F10: MERGED #283 at 65a21c3 (merge_gate all ok on 0df4523; CI 7/7).", true),
		Entry("no Task word", "- F10 MERGED #515 (rebased onto 5b5db8f via rebase_md).", true),
		Entry("a parenthesised part label", "- F10 (a) MERGED #409 at 30b661c (de47d91; merge_gate ok).", true),
		Entry("merged in", "- Task F10: merged in #727 on 2026-11-30.", true),
		// A trial merge of a draft, which is not a merge. A rule that read
		// this as corroboration corroborated 179 of 180 hand-done tasks.
		Entry("a trial merge and an open draft",
			"- F10: override_check PASS (merged tree 0052b8c onto 386cd7f); draft PR #330 opened (89 words).", false),
		Entry("a merge with no pull request named", "- Task F10: MERGED at 65a21c3.", false),
		Entry("another task's merge, in an aside", "- F10: dispatched (BC-18 merged in #403).", false),
		Entry("another task's merge, after a semicolon", "- F10: review clean; BC-18 merged in #403.", false),
		Entry("a line the task is not the subject of", "- Task BC-19: dispatched after F10 merged in #403.", false),
		Entry("a line that is not a list item", "F10 merged in #403.", false),
		Entry("a mention and nothing else", "- Task F10: dispatched (opus, branch f10-goldens).", false),
	)

	It("fails on records it cannot read at all", func() {
		_, err := task.Backfill(filepath.Join(GinkgoT().TempDir(), "absent.txt"), GinkgoT().TempDir())
		Expect(err).To(MatchError(ContainSubstring("hand records")))
	})

	It("fails on a ledger directory it cannot read", func() {
		_, err := task.Backfill(handPath, filepath.Join(GinkgoT().TempDir(), "absent"))
		Expect(err).To(MatchError(ContainSubstring("ledgers")))
	})
})

var _ = Describe("Unrecorded", func() {
	var (
		seeded   []task.Def
		handPath string
	)

	BeforeEach(func() {
		var err error
		seeded, _, err = seed(map[string]string{
			"V-versioning.md": heading("V3b", "done by hand", "nothing.") +
				heading("V22", "under way", "nothing.") +
				heading("V23", "nobody has started it", "nothing."),
		})
		Expect(err).NotTo(HaveOccurred())
		handPath = fileWith("phase2-state.txt", "V3b done\nV22 busy\n")
	})

	It("lists the task no line of the hand record names", func() {
		found, err := task.Unrecorded(seeded, handPath)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(HaveLen(1))
		Expect(found[0].Kind).To(Equal(task.FindingUnrecorded))
		Expect(found[0].Task).To(Equal("V23"))
		Expect(found[0].Loc).To(Equal(handPath))
	})

	It("lists neither a task marked done nor one marked busy", func() {
		// Busy is a record. The kind is for a task nothing says anything
		// about, which is why it is stated once rather than every morning.
		found, err := task.Unrecorded(seeded, handPath)
		Expect(err).NotTo(HaveOccurred())
		for _, f := range found {
			Expect(f.Task).NotTo(BeElementOf("V3b", "V22"))
		}
	})

	It("refuses a record it cannot read, rather than listing the file's tasks as unrecorded", func() {
		// It reads the same file Backfill does, so it refuses what Backfill
		// refuses: a file with one unreadable line would otherwise answer
		// about the tasks the readable lines name and say nothing about the
		// rest, which is the shape of answer this whole command is wrong to
		// give.
		handFile := fileWith("phase2-state.txt", "V12b-p done\nV3b done\nV22 busy\n")
		_, err := task.Unrecorded(seeded, handFile)
		Expect(err).To(MatchError(ContainSubstring(handFile + ":1")))
		Expect(err).To(MatchError(ContainSubstring("V12b-p")))
	})

	It("reads a record carrying a trailing comment", func() {
		found, err := task.Unrecorded(seeded, fileWith("phase2-state.txt",
			"V3b done  # the ledger line\nV22 busy  # dispatched\n"))
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(HaveLen(1))
		Expect(found[0].Task).To(Equal("V23"), "a commented row is a record, so only V23 is unrecorded")
	})

	It("fails on records it cannot read", func() {
		_, err := task.Unrecorded(seeded, filepath.Join(GinkgoT().TempDir(), "absent.txt"))
		Expect(err).To(MatchError(ContainSubstring("hand records")))
	})
})

var _ = Describe("ParseShipmentTable", func() {
	// table is the shape the committed table is written in. Its rows are
	// reviewed before the tool runs; authoring them is not this package's.
	const table = "# The 18 tasks that merged before the log existed.\n" +
		"- task: WP-31\n" +
		"  pr: jhoblitt/rgw-go#729\n" +
		"  merge_commit: 65a21c3b4d5e6f708192a3b4c5d6e7f809102132\n" +
		"  branch: wp31-copyobject-tagging-directive\n" +
		"- task: T-6\n" +
		"  pr: jhoblitt/ceph#21\n" +
		"  merge_commit: 0df4523a1b2c3d4e5f60718293a4b5c6d7e8f901\n" +
		"  branch: t6-s3tests-pin-bump\n"

	It("reads every row", func() {
		rows, err := task.ParseShipmentTable([]byte(table))
		Expect(err).NotTo(HaveOccurred())
		Expect(rows).To(Equal([]task.ShipmentRow{
			{
				Task:   "WP-31",
				PR:     "jhoblitt/rgw-go#729",
				Commit: "65a21c3b4d5e6f708192a3b4c5d6e7f809102132",
				Branch: "wp31-copyobject-tagging-directive",
			},
			{
				Task:   "T-6",
				PR:     "jhoblitt/ceph#21",
				Commit: "0df4523a1b2c3d4e5f60718293a4b5c6d7e8f901",
				Branch: "t6-s3tests-pin-bump",
			},
		}))
	})

	It("takes two rows for one task", func() {
		// A task ships in as many pull requests as it takes.
		rows, err := task.ParseShipmentTable([]byte(table +
			"- task: WP-31\n" +
			"  pr: jhoblitt/rgw-go#731\n" +
			"  merge_commit: 1112131415161718191a1b1c1d1e1f2021222324\n" +
			"  branch: wp31-followup\n"))
		Expect(err).NotTo(HaveOccurred())
		Expect(rows).To(HaveLen(3))
	})

	DescribeTable("refuses a row a reviewer could not check",
		func(row, expected string) {
			_, err := task.ParseShipmentTable([]byte(row))
			Expect(err).To(MatchError(ContainSubstring(expected)))
		},
		// A bare number collides across the three repositories the work lands
		// in, so the row would name a pull request nobody can resolve.
		Entry("a bare pull-request number",
			"- task: WP-31\n  pr: \"729\"\n  merge_commit: 65a21c3b4d5e6f708192a3b4c5d6e7f809102132\n  branch: b\n",
			"owner/repo#number"),
		Entry("a pull request with no repository",
			"- task: WP-31\n  pr: \"#729\"\n  merge_commit: 65a21c3b4d5e6f708192a3b4c5d6e7f809102132\n  branch: b\n",
			"owner/repo#number"),
		// Without the commit the row asserts only that a task shipped in a
		// pull request, which is the unreviewable row this shape forbids.
		Entry("no merge commit",
			"- task: WP-31\n  pr: jhoblitt/rgw-go#729\n  branch: b\n",
			"merge commit"),
		Entry("an abbreviated merge commit",
			"- task: WP-31\n  pr: jhoblitt/rgw-go#729\n  merge_commit: 65a21c3\n  branch: b\n",
			"full object name"),
		Entry("no branch",
			"- task: WP-31\n  pr: jhoblitt/rgw-go#729\n  merge_commit: 65a21c3b4d5e6f708192a3b4c5d6e7f809102132\n",
			"branch"),
		Entry("a task id no grammar spells",
			"- task: V12b-p\n  pr: jhoblitt/rgw-go#729\n  merge_commit: 65a21c3b4d5e6f708192a3b4c5d6e7f809102132\n  branch: b\n",
			"not an id this grammar spells"),
		// A misspelled key would otherwise leave the field empty, and an
		// empty merge commit is the row this shape exists to forbid.
		Entry("a misspelled key",
			"- task: WP-31\n  pr: jhoblitt/rgw-go#729\n  mergecommit: 65a21c3b4d5e6f708192a3b4c5d6e7f809102132\n  branch: b\n",
			"mergecommit"),
		Entry("a table with no row", "# nothing but a comment\n", "no history"),
		Entry("something that is not a table", "task: WP-31\n", "parsing the shipment table"),
	)

	Describe("a table written as more than one YAML document", func() {
		// The measured defect: one Decode reads the rows before the first ---
		// and drops every row after it with no error at all, in the function
		// whose doc promises that no row is skipped. A four-row table split in
		// two reported two shipped, exit 0, and said nothing.
		It("reads all four rows of a four-row table split in two", func() {
			rows, err := task.ParseShipmentTable([]byte(table + "---\n" +
				"- task: V32\n" +
				"  pr: jhoblitt/rgw-go#730\n" +
				"  merge_commit: 1112131415161718191a1b1c1d1e1f2021222324\n" +
				"  branch: v32-multipart\n" +
				"- task: WP-36\n" +
				"  pr: jhoblitt/go-ceph#17\n" +
				"  merge_commit: 2526272829303132333435363738394041424344\n" +
				"  branch: wp36-rgw-bindings\n"))
			Expect(err).NotTo(HaveOccurred())
			Expect(rows).To(HaveLen(4))
			Expect(rows[2].Task).To(Equal("V32"))
			Expect(rows[3].Task).To(Equal("WP-36"))
		})

		It("checks a later document's rows against the earlier documents' too", func() {
			_, err := task.ParseShipmentTable([]byte(table + "---\n" +
				"- task: T-6\n" +
				"  pr: jhoblitt/ceph#21\n" +
				"  merge_commit: 0df4523a1b2c3d4e5f60718293a4b5c6d7e8f901\n" +
				"  branch: t6-s3tests-pin-bump\n"))
			Expect(err).To(MatchError(ContainSubstring("row 3 repeats row 2")))
		})

		It("refuses a later document that is not a table, rather than stopping at the one before it", func() {
			_, err := task.ParseShipmentTable([]byte(table + "---\ntask: WP-31\n"))
			Expect(err).To(MatchError(ContainSubstring("parsing the shipment table")))
		})
	})

	It("refuses a row repeated exactly", func() {
		// A copy somebody forgot to edit would record one merge twice, in a
		// log that cannot be edited afterwards.
		_, err := task.ParseShipmentTable([]byte(table +
			"- task: T-6\n" +
			"  pr: jhoblitt/ceph#21\n" +
			"  merge_commit: 0df4523a1b2c3d4e5f60718293a4b5c6d7e8f901\n" +
			"  branch: t6-s3tests-pin-bump\n"))
		Expect(err).To(MatchError(ContainSubstring("row 3 repeats row 2")))
	})
})
