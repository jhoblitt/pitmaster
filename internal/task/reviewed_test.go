package task_test

import (
	"fmt"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// ntRecord is the shape the committed non-task record is written in: one row
// per pull request, the merge commit a reviewer reads it with, and the
// category and reason a `Task: none (<category>)` trailer would have carried.
const ntRecord = "# The merges of the conversion itself, before the check existed.\n" +
	"- pr: jhoblitt/rgw-go#731\n" +
	"  merge_commit: 65a21c3b4d5e6f708192a3b4c5d6e7f809102132\n" +
	"  category: process\n" +
	"  reason: moved the task log's own tooling into the repository\n" +
	"- pr: jhoblitt/rgw-go#739\n" +
	"  merge_commit: 0df4523a1b2c3d4e5f60718293a4b5c6d7e8f901\n" +
	"  category: dependency\n" +
	"  reason: bumped golang.org/x/net to v0.64.0\n"

// ntRow is one row written out, so that a spec asserting a refusal says in
// its own text which field it broke.
func ntRow(pr, commit, category, reason string) string {
	row := "- pr: " + pr + "\n"
	if commit != "" {
		row += "  merge_commit: " + commit + "\n"
	}
	if category != "" {
		row += "  category: " + category + "\n"
	}
	if reason != "" {
		row += "  reason: " + reason + "\n"
	}
	return row
}

const ntCommit = "65a21c3b4d5e6f708192a3b4c5d6e7f809102132"

var _ = Describe("ParseNonTaskTable", func() {
	It("reads every row, each carrying the line a reader opens the file at", func() {
		rows, err := task.ParseNonTaskTable("docs/tasks/nontask.yml", []byte(ntRecord))
		Expect(err).NotTo(HaveOccurred())
		Expect(rows).To(Equal([]task.NonTaskRow{
			{
				PR:       "jhoblitt/rgw-go#731",
				Commit:   "65a21c3b4d5e6f708192a3b4c5d6e7f809102132",
				Category: "process",
				Reason:   "moved the task log's own tooling into the repository",
				Loc:      "docs/tasks/nontask.yml:2",
			},
			{
				PR:       "jhoblitt/rgw-go#739",
				Commit:   "0df4523a1b2c3d4e5f60718293a4b5c6d7e8f901",
				Category: "dependency",
				Reason:   "bumped golang.org/x/net to v0.64.0",
				Loc:      "docs/tasks/nontask.yml:6",
			},
		}))
	})

	DescribeTable("refuses a row a reviewer could not check, naming the file and the line",
		func(row, expected string) {
			_, err := task.ParseNonTaskTable("docs/tasks/nontask.yml", []byte(ntRecord+row))
			Expect(err).To(MatchError(ContainSubstring(expected)))
			Expect(err).To(MatchError(ContainSubstring("docs/tasks/nontask.yml:10")),
				"the row's own line, counted in the file")
		},
		// A bare number collides across the three repositories the work lands
		// in, so the row would retire a finding about a pull request nobody can
		// resolve -- or about another repository's.
		Entry("a bare pull-request number",
			ntRow(`"731"`, ntCommit, "process", "the tooling"), "owner/repo#number"),
		Entry("a pull request with no repository",
			ntRow(`"#731"`, ntCommit, "process", "the tooling"), "owner/repo#number"),
		// A row covers exactly one pull request. A span of numbers would retire
		// every finding in it, the ones nobody has read included, which is the
		// wholesale silence this record must never become.
		Entry("a range of pull requests",
			ntRow("jhoblitt/rgw-go#731-743", ntCommit, "process", "the tooling"), "owner/repo#number"),
		Entry("a glob over repositories",
			ntRow(`"jhoblitt/*#731"`, ntCommit, "process", "the tooling"), "owner/repo#number"),
		// Without the commit the row asserts only that a merge was not task
		// work, which the reviewer has nothing of their own to read it against.
		Entry("no merge commit",
			ntRow("jhoblitt/rgw-go#740", "", "process", "the tooling"), "merge commit"),
		Entry("an abbreviated merge commit",
			ntRow("jhoblitt/rgw-go#740", "65a21c3", "process", "the tooling"), "full object name"),
		// A bare `none` is an error in the live channel, so a retroactive row
		// that said less than the live gate asks for would be the lax path to
		// the same answer.
		Entry("no category",
			ntRow("jhoblitt/rgw-go#740", ntCommit, "", "the tooling"), "no category"),
		Entry("a blank category",
			ntRow("jhoblitt/rgw-go#740", ntCommit, `"  "`, "the tooling"), "no category"),
		Entry("no reason",
			ntRow("jhoblitt/rgw-go#740", ntCommit, "process", ""), "no reason"),
		Entry("a blank reason",
			ntRow("jhoblitt/rgw-go#740", ntCommit, "process", `"  "`), "no reason"),
	)

	It("refuses a misspelled key, naming the file and the key's own line", func() {
		// A misspelled key would otherwise leave its field empty, and an empty
		// merge commit is the unreviewable row this shape exists to forbid.
		_, err := task.ParseNonTaskTable("docs/tasks/nontask.yml", []byte(ntRecord+
			"- pr: jhoblitt/rgw-go#740\n  mergecommit: "+ntCommit+"\n  category: process\n  reason: the tooling\n"))
		Expect(err).To(MatchError(ContainSubstring("docs/tasks/nontask.yml")))
		Expect(err).To(MatchError(ContainSubstring("mergecommit")))
		Expect(err).To(MatchError(ContainSubstring("line 11")), "the key the decoder could not place")
	})

	It("refuses a second row for one pull request, naming the row that already accounts for it", func() {
		// A pull request merges once, so two rows are a copy somebody forgot to
		// edit or two reasons for one merge, and a reader cannot be told which.
		_, err := task.ParseNonTaskTable("docs/tasks/nontask.yml", []byte(ntRecord+
			ntRow("jhoblitt/rgw-go#731", ntCommit, "plan", "a second account of the same merge")))
		Expect(err).To(MatchError(ContainSubstring("docs/tasks/nontask.yml:10")))
		Expect(err).To(MatchError(ContainSubstring("the row at docs/tasks/nontask.yml:2 already accounts for")))
	})

	It("refuses a record with no row, because an empty one reads as a record that accounts for everything", func() {
		_, err := task.ParseNonTaskTable("docs/tasks/nontask.yml", []byte("# nothing but a comment\n"))
		Expect(err).To(MatchError(ContainSubstring("holds no row")))
	})

	It("refuses something that is not a table", func() {
		_, err := task.ParseNonTaskTable("docs/tasks/nontask.yml", []byte("pr: jhoblitt/rgw-go#731\n"))
		Expect(err).To(MatchError(ContainSubstring("docs/tasks/nontask.yml")))
	})

	Describe("a record written as more than one YAML document", func() {
		// The measured defect: one Decode reads the rows before the first ---
		// and drops every row after it with no error at all, in a function
		// whose doc promises that no row is skipped.
		It("reads all four rows of a four-row record split in two", func() {
			rows, err := task.ParseNonTaskTable("docs/tasks/nontask.yml", []byte(
				ntRecord+"---\n"+
					ntRow("jhoblitt/rgw-go#740", ntCommit, "plan", "wrote the phase 3 plan")+
					ntRow("jhoblitt/ceph#22", "0df4523a1b2c3d4e5f60718293a4b5c6d7e8f901", "registry", "recorded an upstream defect")))
			Expect(err).NotTo(HaveOccurred())
			Expect(rows).To(HaveLen(4))
			Expect(rows[2].PR).To(Equal("jhoblitt/rgw-go#740"))
			Expect(rows[3].PR).To(Equal("jhoblitt/ceph#22"))
		})

		It("counts a later document's line in the file, so a reader opens the file at the row", func() {
			_, err := task.ParseNonTaskTable("docs/tasks/nontask.yml", []byte(
				ntRecord+"---\n"+ntRow("jhoblitt/rgw-go#740", "65a21c3", "plan", "wrote the plan")))
			Expect(err).To(MatchError(ContainSubstring("docs/tasks/nontask.yml:11")))
		})

		It("checks a later document's rows against the earlier documents' too", func() {
			_, err := task.ParseNonTaskTable("docs/tasks/nontask.yml", []byte(
				ntRecord+"---\n"+ntRow("jhoblitt/rgw-go#731", ntCommit, "plan", "a second account")))
			Expect(err).To(MatchError(ContainSubstring("the row at docs/tasks/nontask.yml:2 already accounts for")))
		})
	})
})

var _ = Describe("LoadNonTask", func() {
	// ntConfig is a config naming the record at the path the repository below
	// holds it at.
	ntConfig := func(file string) task.Config {
		cfg := recConfig()
		cfg.NonTaskFile = file
		return cfg
	}

	It("reads the record out of the ref, never the working tree", func() {
		repo := recPlanRepo(map[string]string{
			"docs/plans/V.md":        "# unit V\n",
			"docs/tasks/nontask.yml": ntRecord,
		})
		// The working tree now says something the committed tree does not, and
		// the committed tree is the only one a reviewer has read.
		Expect(os.WriteFile(filepath.Join(repo, "docs/tasks/nontask.yml"),
			[]byte(ntRecord+ntRow("jhoblitt/rgw-go#999", ntCommit, "process", "never reviewed")),
			0o600)).To(Succeed())

		rows, err := task.LoadNonTask(repo, "main", ntConfig("docs/tasks/nontask.yml"))
		Expect(err).NotTo(HaveOccurred())
		Expect(rows).To(HaveLen(2), "the two rows the ref holds, and not the third in the working tree")
	})

	It("reads nothing, and refuses nothing, where the config names no record", func() {
		repo := recPlanRepo(map[string]string{"docs/plans/V.md": "# unit V\n"})
		rows, err := task.LoadNonTask(repo, "main", recConfig())
		Expect(err).NotTo(HaveOccurred())
		Expect(rows).To(BeEmpty())
	})

	It("refuses a config naming a record the ref does not hold, because its rows are the errors about to be reported", func() {
		repo := recPlanRepo(map[string]string{"docs/plans/V.md": "# unit V\n"})
		_, err := task.LoadNonTask(repo, "main", ntConfig("docs/tasks/nontask.yml"))
		Expect(err).To(MatchError(ContainSubstring("does not hold it")))
	})

	It("names the record's path and line in a row it refuses", func() {
		repo := recPlanRepo(map[string]string{
			"docs/plans/V.md":        "# unit V\n",
			"docs/tasks/nontask.yml": ntRow("jhoblitt/rgw-go#731", "65a21c3", "process", "the tooling"),
		})
		_, err := task.LoadNonTask(repo, "main", ntConfig("docs/tasks/nontask.yml"))
		Expect(err).To(MatchError(ContainSubstring("docs/tasks/nontask.yml:1")))
	})
})

var _ = Describe("Config.Validate, the non-task record's path", func() {
	It("refuses an absolute path, which git cannot read out of a tree", func() {
		cfg := recConfig()
		cfg.NonTaskFile = "/etc/nontask.yml"
		Expect(cfg.Validate()).To(MatchError(ContainSubstring("from the repository root")))
	})

	It("refuses a path that leaves the repository", func() {
		cfg := recConfig()
		cfg.NonTaskFile = "../elsewhere/nontask.yml"
		Expect(cfg.Validate()).To(MatchError(ContainSubstring("leaves the repository")))
	})

	It("takes a path from the repository root", func() {
		cfg := recConfig()
		cfg.NonTaskFile = "docs/tasks/nontask.yml"
		Expect(cfg.Validate()).To(Succeed())
	})
})

// ntCommitFor is the merge commit the specs' pull request number merged as: a
// full object name, one per number, so that a row carrying a commit is either
// that pull request's or demonstrably another merge's.
func ntCommitFor(number int) string { return fmt.Sprintf("%040x", number) }

// ntPR is a merged pull request this board cannot attribute, carrying the
// merge commit a row has to match before it may excuse anything
// (reconcile.go, vouches). recPR's own commit is abbreviated, which is what a
// spec writes where the point is that a row cannot be checked.
func ntPR(number int) task.PR {
	pr := recPR(number)
	pr.MergeCommit = ntCommitFor(number)
	return pr
}

// ntRecordFor is the record that accounts for the pull requests given, each
// row carrying that pull request's own merge commit and a reason naming it, so
// that a spec can show the row being checked and its reason reaching the
// report. A spec about a row that does not match writes the mismatch itself.
func ntRecordFor(prs ...task.PR) []task.NonTaskRow {
	rows := make([]task.NonTaskRow, 0, len(prs))
	for i, pr := range prs {
		rows = append(rows, task.NonTaskRow{
			PR:       pr.String(),
			Commit:   ntCommitFor(pr.Number),
			Category: "process",
			Reason:   "the conversion's own tooling, " + pr.String(),
			Loc:      fmt.Sprintf("docs/tasks/nontask.yml:%d", i+1),
		})
	}
	return rows
}
