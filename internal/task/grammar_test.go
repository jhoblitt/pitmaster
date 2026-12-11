package task

// This file is the seam's proof. Everything else in the suite reads the one
// dialect this binary implements, which cannot show that LoadDefs is
// independent of it. So here is a second dialect -- a line-oriented format
// with nothing Markdown about it -- driving the same loader, and the loader's
// own rules asserted through it: which files are read, what a repeated id
// does, where criteria come from.
//
// It lives inside the package because the injection point it uses, loadDefs,
// is not API: a dialect is named in a tracked repository's config and built
// by NewGrammar, so nothing outside this package ever supplies one.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	// The Ginkgo DSL is taken from its dsl/ subpackages rather than
	// dot-imported from the root: the root's deprecated DSL exports Done,
	// which this package already uses for an event kind.
	. "github.com/onsi/ginkgo/v2/dsl/core"
	. "github.com/onsi/gomega"
)

// lineGrammar is the second dialect. A definition is one line,
// `<id>|<title>|<prerequisites>`, and a prerequisite ending in `!` wants a
// merged release. It shares not one rule with markdownBoldField.
type lineGrammar struct{}

func (lineGrammar) Read(src Source) ([]Declared, []Finding) {
	var declared []Declared
	for i, line := range strings.Split(string(src.Data), "\n") {
		fields := strings.Split(strings.TrimSpace(line), "|")
		if len(fields) != 3 {
			continue
		}
		declared = append(declared, Declared{
			Def:         Def{ID: fields[0], Title: fields[1], Unit: "line", Heading: line},
			Dep:         fields[2],
			HasDep:      true,
			Path:        src.Path,
			HeadingLine: i + 1,
			DepLine:     i + 1,
		})
	}
	return declared, nil
}

func (lineGrammar) Blockers(dec Declared, defs map[string]Def) ([]Blocker, []Finding) {
	var blockers []Blocker
	var findings []Finding
	for field := range strings.SplitSeq(dec.Dep, " ") {
		if field == "" {
			continue
		}
		id, merged := strings.CutSuffix(field, "!")
		rel := ReleaseDone
		if merged {
			rel = ReleaseMerged
		}
		if _, defined := defs[id]; !defined {
			findings = append(findings, Finding{
				Kind: FindingUnknown, Task: dec.Def.ID, Loc: at(dec.Path, dec.DepLine),
				Msg: fmt.Sprintf("the prerequisite %s names a task no definition declares", id),
			})
		}
		blockers = append(blockers, Blocker{Task: id, On: OpClaim, Rel: rel})
	}
	return blockers, findings
}

// lineRepo commits a repository in the second dialect's format.
func lineRepo(files map[string]string) string {
	dir := GinkgoT().TempDir()
	for name, body := range files {
		full := filepath.Join(dir, name)
		Expect(os.MkdirAll(filepath.Dir(full), 0o750)).To(Succeed())
		Expect(os.WriteFile(full, []byte(body), 0o600)).To(Succeed())
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "fixtures"},
	} {
		cmd := exec.CommandContext(GinkgoT().Context(), "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=pitmaster specs", "GIT_AUTHOR_EMAIL=specs@example.invalid",
			"GIT_COMMITTER_NAME=pitmaster specs", "GIT_COMMITTER_EMAIL=specs@example.invalid",
		)
		out, err := cmd.CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "git %s: %s", strings.Join(args, " "), out)
	}
	return dir
}

var _ = Describe("the loader against a second dialect", func() {
	var cfg Config

	BeforeEach(func() {
		cfg = Config{PlanGlobs: []string{"tasks/*.txt"}, CriteriaDir: "crit"}
	})

	It("loads definitions a dialect of its own reads, with no change to the loader", func() {
		repo := lineRepo(map[string]string{
			"tasks/a.txt": "A1|the first|\nA2|the second|A1 A3!\n",
			"crit/A2.yml": "- text: \"the gate is green\"\n  command: [\"make\", \"check\"]\n",
		})
		defs, findings, err := loadDefs(repo, "HEAD", cfg, lineGrammar{})
		Expect(err).NotTo(HaveOccurred())

		Expect(defs).To(HaveLen(2))
		Expect(defs["A2"].Title).To(Equal("the second"))
		Expect(defs["A2"].Blockers).To(Equal([]Blocker{
			{Task: "A1", On: OpClaim, Rel: ReleaseDone},
			{Task: "A3", On: OpClaim, Rel: ReleaseMerged},
		}))
		Expect(defs["A2"].Criteria).To(Equal([]Criterion{
			{Text: "the gate is green", Command: []string{"make", "check"}},
		}))
		Expect(findings).To(HaveLen(1))
		Expect(findings[0].Kind).To(Equal(FindingUnknown))
		Expect(findings[0].Msg).To(ContainSubstring("A3"))
	})

	It("reads only the files the globs name, whatever the dialect", func() {
		repo := lineRepo(map[string]string{
			"tasks/a.txt":     "A1|the first|\n",
			"tasks/a.md":      "B1|not a txt file|\n",
			"elsewhere/a.txt": "B2|outside the glob|\n",
		})
		defs, _, err := loadDefs(repo, "HEAD", cfg, lineGrammar{})
		Expect(err).NotTo(HaveOccurred())
		Expect(defs).To(HaveLen(1))
		Expect(defs).To(HaveKey("A1"))
	})

	It("keeps the first of two definitions claiming one id and says so", func() {
		repo := lineRepo(map[string]string{
			"tasks/a.txt": "A1|the first|\n",
			"tasks/b.txt": "A1|the second|\n",
		})
		defs, findings, err := loadDefs(repo, "HEAD", cfg, lineGrammar{})
		Expect(err).NotTo(HaveOccurred())
		Expect(defs["A1"].Title).To(Equal("the first"), "the earlier path wins, so the load is reproducible")
		Expect(findings).To(ConsistOf(Finding{
			Kind: FindingDuplicate, Task: "A1", Loc: "tasks/b.txt:1",
			Msg: "a second definition claims this id; the one at tasks/a.txt:1 is the one loaded",
		}))
	})
})
