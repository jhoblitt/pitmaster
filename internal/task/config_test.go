package task_test

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

var _ = Describe("LoadConfig", func() {
	It("reads a repository's conventions out of the ref", func() {
		cfg, err := task.LoadConfig(fixtureRepo(nil), "HEAD")
		Expect(err).NotTo(HaveOccurred())
		Expect(cfg).To(Equal(task.Config{
			PlanGlobs:   []string{"plans/*.md"},
			CriteriaDir: "criteria",
			Grammar: task.GrammarConfig{
				Name:  task.GrammarMarkdownBoldField,
				Field: "Depends on:",
				ID:    `[A-Za-z]+-?[0-9]+[a-z]?`,
			},
		}))
	})

	It("reads the ref and not the working tree", func() {
		repo := fixtureRepo(nil)
		Expect(os.WriteFile(filepath.Join(repo, task.ConfigFile),
			[]byte("plans:\n  - somewhere/else/*.md\n"), 0o600)).To(Succeed())

		cfg, err := task.LoadConfig(repo, "HEAD")
		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.PlanGlobs).To(Equal([]string{"plans/*.md"}))
	})

	It("refuses a repository that has not said where its definitions live", func() {
		repo := GinkgoT().TempDir()
		runGit(repo, "init", "-q", "-b", "main")
		Expect(os.WriteFile(filepath.Join(repo, "README.md"), []byte("nothing here\n"), 0o600)).To(Succeed())
		runGit(repo, "add", "-A")
		runGit(repo, "commit", "-q", "-m", "no config")

		_, err := task.LoadConfig(repo, "HEAD")
		Expect(err).To(MatchError(task.ErrNoConfig))
	})

	It("fails on a ref that does not exist", func() {
		_, err := task.LoadConfig(fixtureRepo(nil), "refs/heads/nope")
		Expect(err).To(HaveOccurred())
		Expect(err).NotTo(MatchError(task.ErrNoConfig), "a missing ref is not a missing config")
	})

	DescribeTable("refuses a config it cannot load anything from",
		func(body, want string) {
			repo := fixtureRepo(map[string]string{task.ConfigFile: body})
			_, err := task.LoadConfig(repo, "HEAD")
			Expect(err).To(MatchError(ContainSubstring(want)))
		},
		Entry("no plans", "criteria: criteria\ngrammar:\n  name: markdown-bold-field\n  field: \"Depends on:\"\n  id: 'S[0-9]+'\n",
			"plans"),
		Entry("an unknown dialect", "plans: [\"plans/*.md\"]\ngrammar:\n  name: ini-sections\n  field: \"Depends on:\"\n  id: 'S[0-9]+'\n",
			"grammar.name"),
		Entry("no field label", "plans: [\"plans/*.md\"]\ngrammar:\n  name: markdown-bold-field\n  id: 'S[0-9]+'\n",
			"grammar.field"),
		Entry("an id pattern that does not compile", "plans: [\"plans/*.md\"]\ngrammar:\n  name: markdown-bold-field\n  field: \"Depends on:\"\n  id: '['\n",
			"grammar.id"),
		Entry("a malformed glob", "plans: [\"plans/[.md\"]\ngrammar:\n  name: markdown-bold-field\n  field: \"Depends on:\"\n  id: 'S[0-9]+'\n",
			"plans pattern"),
		// A misspelled key would otherwise leave its field at the zero value,
		// and a load that then finds no definitions reports nothing wrong.
		Entry("a misspelled key", "plan: [\"plans/*.md\"]\ngrammar:\n  name: markdown-bold-field\n  field: \"Depends on:\"\n  id: 'S[0-9]+'\n",
			"plan"),
		Entry("YAML that does not parse", "plans: [\"plans/*.md\"\n", "parsing"),
	)

	It("loads a repository that keeps no criteria files", func() {
		repo := fixtureRepo(map[string]string{
			task.ConfigFile: "plans: [\"plans/*.md\"]\ngrammar:\n  name: markdown-bold-field\n  field: \"Depends on:\"\n  id: '[A-Za-z]+-?[0-9]+[a-z]?'\n",
		})
		cfg, err := task.LoadConfig(repo, "HEAD")
		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.CriteriaDir).To(BeEmpty())

		defs, _, err := task.LoadDefs(repo, "HEAD", cfg)
		Expect(err).NotTo(HaveOccurred())
		Expect(defs["S2"].Criteria).To(BeEmpty(), "with no criteria directory, nothing is attached")
	})
})
