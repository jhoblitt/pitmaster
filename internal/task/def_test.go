package task_test

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// goldenPath holds the parser's whole output over the fixture set. The brief
// adapts the plan here: the first consumer's 216/35/12 counts are its own and
// its plan files are not in this repository, so the fixtures below cover every
// rule instead, and verifying those counts belongs to the task that converts
// that repository.
const goldenPath = "testdata/defs.golden"

// updateGolden rewrites the golden file instead of comparing against it.
const updateGolden = "PITMASTER_UPDATE_GOLDEN"

// fixtureRepo copies testdata/repo into a fresh repository, writes the extra
// files over it, and commits the lot. A fixture has to be committed because a
// load reads a ref through git and never the working tree.
func fixtureRepo(extra map[string]string) string {
	dir := GinkgoT().TempDir()
	Expect(os.CopyFS(dir, os.DirFS("testdata/repo"))).To(Succeed())
	for name, body := range extra {
		full := filepath.Join(dir, name)
		Expect(os.MkdirAll(filepath.Dir(full), 0o750)).To(Succeed())
		Expect(os.WriteFile(full, []byte(body), 0o600)).To(Succeed())
	}
	runGit(dir, "init", "-q", "-b", "main")
	runGit(dir, "add", "-A")
	runGit(dir, "commit", "-q", "-m", "fixtures")
	return dir
}

// runGit runs one git command in dir with the host's git configuration out of
// the way, so a fixture repository is the same repository whoever runs the
// suite.
func runGit(dir string, args ...string) {
	cmd := exec.CommandContext(GinkgoT().Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=pitmaster specs",
		"GIT_AUTHOR_EMAIL=specs@example.invalid",
		"GIT_COMMITTER_NAME=pitmaster specs",
		"GIT_COMMITTER_EMAIL=specs@example.invalid",
	)
	out, err := cmd.CombinedOutput()
	Expect(err).NotTo(HaveOccurred(), "git %s: %s", strings.Join(args, " "), out)
}

// render writes a whole load out in a form a reviewer reads and a diff fails
// on: every definition with its hash, every blocker, and every finding.
func render(defs map[string]task.Def, findings []task.Finding) string {
	var b strings.Builder
	b.WriteString("# definitions\n")
	for _, id := range slices.Sorted(maps.Keys(defs)) {
		d := defs[id]
		fmt.Fprintf(&b, "\n%s unit=%s hash=%s\n", d.ID, d.Unit, d.Hash())
		fmt.Fprintf(&b, "  title:   %s\n", d.Title)
		fmt.Fprintf(&b, "  heading: %s\n", d.Heading)
		for i, c := range d.Criteria {
			fmt.Fprintf(&b, "  criterion %d: %s", i, c.Text)
			if len(c.Command) > 0 {
				fmt.Fprintf(&b, " [%s]", strings.Join(c.Command, " "))
			}
			b.WriteString("\n")
		}
		for _, bl := range d.Blockers {
			fmt.Fprintf(&b, "  blocker: %s on=%s rel=%s\n", bl.Task, bl.On, bl.Rel)
		}
	}
	b.WriteString("\n# findings\n\n")
	for _, f := range findings {
		fmt.Fprintf(&b, "%s\n", f)
	}
	return b.String()
}

// kindsFor collects the kinds of every finding reported against one task, so
// a spec can assert what the load said about it without quoting a message.
func kindsFor(findings []task.Finding, id string) []task.FindingKind {
	var kinds []task.FindingKind
	for _, f := range findings {
		if f.Task == id {
			kinds = append(kinds, f.Kind)
		}
	}
	return kinds
}

var _ = Describe("LoadDefs", func() {
	var (
		repo     string
		cfg      task.Config
		defs     map[string]task.Def
		findings []task.Finding
	)

	BeforeEach(func() {
		repo = fixtureRepo(nil)
		var err error
		cfg, err = task.LoadConfig(repo, "HEAD")
		Expect(err).NotTo(HaveOccurred())
		defs, findings, err = task.LoadDefs(repo, "HEAD", cfg)
		Expect(err).NotTo(HaveOccurred())
	})

	It("matches the golden file over the whole fixture set", func() {
		got := render(defs, findings)
		if os.Getenv(updateGolden) != "" {
			Expect(os.WriteFile(goldenPath, []byte(got), 0o600)).To(Succeed())
			Skip("golden file rewritten; unset " + updateGolden + " to compare against it")
		}
		want, err := os.ReadFile(goldenPath)
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal(string(want)), "the parse changed; rerun with %s=1 to review the new golden", updateGolden)
	})

	It("takes a unit from the definition and not from the id's prefix", func() {
		Expect(defs).To(HaveKey("WP-22"))
		Expect(defs["WP-22"].Unit).To(Equal("T"), "WP-22 is defined in the T unit's file")
	})

	It("reads the ref and not the working tree", func() {
		Expect(os.WriteFile(filepath.Join(repo, "plans", "V-versioning.md"),
			[]byte("### Task V0: rewritten in the working tree\n\n- **Depends on:** nothing.\n"), 0o600)).To(Succeed())

		again, _, err := task.LoadDefs(repo, "HEAD", cfg)
		Expect(err).NotTo(HaveOccurred())
		Expect(again["V0"].Title).To(Equal("the base"))
		Expect(again).To(HaveKey("V13"), "the committed file still defines V13")
	})

	It("reads only the files the globs name", func() {
		Expect(defs).NotTo(HaveKey("S8"), "notes.txt is not matched by plans/*.md")
		Expect(defs).NotTo(HaveKey("S9"), "docs/elsewhere.md is outside the globs")
	})

	It("loads a task with no criteria file and gives it none", func() {
		Expect(defs).To(HaveKey("S3"))
		Expect(defs["S3"].Criteria).To(BeEmpty())
		Expect(kindsFor(findings, "S3")).To(BeEmpty())
	})

	It("attaches criteria in the order a result's position refers to", func() {
		Expect(defs["S2"].Criteria).To(Equal([]task.Criterion{
			{Text: "make check is green", Command: []string{"make", "check"}},
			{Text: "the owner has read the diff"},
		}))
	})

	It("reports a criteria file naming a task no definition declares", func() {
		Expect(findings).To(ContainElement(task.Finding{
			Kind: task.FindingUnknown,
			Task: "ZZ-1",
			Loc:  "criteria/ZZ-1.yml",
			Msg:  "a criteria file names a task no definition declares",
		}))
	})

	It("reports a criteria file that will not parse rather than failing the load", func() {
		// A misspelled key is the subtle case: dropped silently, it would
		// leave a criterion with no command that nothing could check.
		bad := fixtureRepo(map[string]string{
			"criteria/S3.yml": "- text: \"a criterion\"\n  commands: [\"make\", \"check\"]\n",
		})
		loaded, found, err := task.LoadDefs(bad, "HEAD", cfg)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded["S3"].Criteria).To(BeEmpty())
		Expect(kindsFor(found, "S3")).To(ConsistOf(task.FindingUnparsed))
	})

	It("reports a second definition claiming an id and keeps the first", func() {
		Expect(defs["S1"].Unit).To(Equal("S"), "the definition in S-storage.md is the one loaded")
		Expect(findings).To(ContainElement(task.Finding{
			Kind: task.FindingDuplicate,
			Task: "S1",
			Loc:  "plans/Z-duplicates.md:3",
			Msg:  "a second definition claims this id; the one at plans/S-storage.md:19 is the one loaded",
		}))
	})

	It("refuses a config whose grammar is not implemented", func() {
		cfg.Grammar.Name = "ini-sections"
		_, _, err := task.LoadDefs(repo, "HEAD", cfg)
		Expect(err).To(MatchError(ContainSubstring("ini-sections")))
	})

	It("fails on a ref that does not exist", func() {
		_, _, err := task.LoadDefs(repo, "refs/heads/nope", cfg)
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("Def.Hash", func() {
	// subject is the definition every spec below varies one thing in. A
	// claim records this hash and a close is checked against it, so what the
	// hash covers decides which later edit invalidates a judgment.
	var subject task.Def

	BeforeEach(func() {
		subject = task.Def{
			ID: "V22", Title: "versioned writes", Unit: "V", Heading: "Task V22: versioned writes",
			Criteria: []task.Criterion{
				{Text: "make check is green", Command: []string{"make", "check"}},
				{Text: "the owner has read the diff"},
			},
			Blockers: []task.Blocker{
				{Task: "V0", On: task.OpClaim, Rel: task.ReleaseDone},
				{Task: "V7", On: task.OpClaim, Rel: task.ReleaseMerged},
			},
		}
	})

	It("ignores whitespace in a criterion's text", func() {
		reflowed := subject
		reflowed.Criteria = slices.Clone(subject.Criteria)
		reflowed.Criteria[0].Text = "  make   check\n\tis green  "
		Expect(reflowed.Hash()).To(Equal(subject.Hash()))
	})

	It("ignores the order the blockers were declared in", func() {
		reordered := subject
		reordered.Blockers = []task.Blocker{subject.Blockers[1], subject.Blockers[0]}
		Expect(reordered.Hash()).To(Equal(subject.Hash()))
	})

	It("ignores the prose a plan edit can reflow", func() {
		rewritten := subject
		rewritten.Title = "versioned writes, rewritten"
		rewritten.Unit = "WP"
		rewritten.Heading = "Task V22: something else entirely"
		Expect(rewritten.Hash()).To(Equal(subject.Hash()))
	})

	DescribeTable("changes when the judgment's subject changes",
		func(change func(d *task.Def)) {
			changed := subject
			changed.Criteria = slices.Clone(subject.Criteria)
			changed.Blockers = slices.Clone(subject.Blockers)
			change(&changed)
			Expect(changed.Hash()).NotTo(Equal(subject.Hash()))
		},
		Entry("a criterion's text", func(d *task.Def) { d.Criteria[0].Text = "make test is green" }),
		Entry("a criterion's command", func(d *task.Def) { d.Criteria[0].Command = []string{"make", "test"} }),
		Entry("a criterion dropped", func(d *task.Def) { d.Criteria = d.Criteria[:1] }),
		Entry("a criterion's order", func(d *task.Def) {
			d.Criteria = []task.Criterion{d.Criteria[1], d.Criteria[0]}
		}),
		Entry("a blocker added", func(d *task.Def) {
			d.Blockers = append(d.Blockers, task.Blocker{Task: "V9", On: task.OpClaim, Rel: task.ReleaseDone})
		}),
		Entry("a blocker's release condition", func(d *task.Def) { d.Blockers[0].Rel = task.ReleaseMerged }),
		Entry("a blocker's operation", func(d *task.Def) { d.Blockers[0].On = task.OpClose }),
		// The id is in the hash so that two tasks carrying the same criteria
		// and the same blockers cannot share one, which would let a mix-up
		// between them pass unseen.
		Entry("the task's id", func(d *task.Def) { d.ID = "V23" }),
	)

	It("gives a definition with nothing in it a hash of its own", func() {
		Expect(task.Def{}.Hash()).NotTo(Equal(task.Def{ID: "V22"}.Hash()))
	})
})
