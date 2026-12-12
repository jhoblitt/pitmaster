package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// stubGH puts a gh on PATH that answers every invocation with one JSON
// document, so the verbs that ask the forge are exercised end to end without
// a network and without a second way of injecting a lookup.
//
// The command lookup is a real seam: internal/forge runs `gh` and finds it on
// PATH, which is also how a token-scoped wrapper would be put in front of it.
func stubGH(body string) {
	dir := GinkgoT().TempDir()
	script := "#!/bin/sh\ncat <<'JSON'\n" + body + "\nJSON\n"
	Expect(os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o700)).To(Succeed()) //nolint:gosec // an executable the spec runs itself
	GinkgoT().Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// mergedPR is one pull request as gh reports it.
func mergedPR(number int, mergedAt, body string) string {
	type author struct {
		Login string `json:"login"`
		IsBot bool   `json:"is_bot"`
	}
	listing := struct {
		Number      int               `json:"number"`
		Body        string            `json:"body"`
		MergedAt    string            `json:"mergedAt"`
		MergeCommit map[string]string `json:"mergeCommit"`
		Author      author            `json:"author"`
	}{
		Number:      number,
		Body:        body,
		MergedAt:    mergedAt,
		MergeCommit: map[string]string{"oid": strings.Repeat("b", 40)},
		Author:      author{Login: "jhoblitt"},
	}
	data, err := json.Marshal([]any{listing})
	Expect(err).NotTo(HaveOccurred())
	return string(data)
}

var _ = Describe("the verbs that read the forge", func() {
	var (
		repo string
		at   []string
	)

	BeforeEach(func() {
		repo = trackedRepo()
		at = []string{"--repo", repo, "--ref", "main", "--actor", "the specs", "--log-level", "error"}
	})

	args := func(rest ...string) []string {
		return append(append([]string{}, at...), rest...)
	}

	// forgeArgs is the boundary and the repository the two forge verbs need.
	forgeArgs := func(rest ...string) []string {
		return args(append([]string{
			"--forge", "jhoblitt/rgw-go", "--since", "2026-12-01T00:00:00Z",
		}, rest...)...)
	}

	Describe("sync", func() {
		It("records what the forge says merged, and is what makes a task shipped", func() {
			stubGH(mergedPR(42, "2026-12-05T10:00:00Z", "a change\n\nTask: S1\n"))
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(append(forgeArgs(), "sync")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("jhoblitt/rgw-go#42"))

			board := invoke(args("status", "--format", "json")...)
			var parsed task.Board
			Expect(json.Unmarshal([]byte(board.stdout), &parsed)).To(Succeed())
			Expect(parsed.Totals.Shipped).To(Equal(1))
		})

		It("is idempotent, so a timer and a merge notification can both run it", func() {
			stubGH(mergedPR(42, "2026-12-05T10:00:00Z", "a change\n\nTask: S1\n"))
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))
			Expect(invoke(append(forgeArgs(), "sync")...).code).To(Equal(0))

			again := invoke(append(forgeArgs(), "sync")...)
			Expect(again.err).NotTo(HaveOccurred(), "stderr: %s", again.stderr)
			Expect(again.stdout).To(ContainSubstring("nothing new has merged"))
		})

		It("exits 2 where no boundary bounds it", func() {
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(args("sync", "--forge", "jhoblitt/rgw-go")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("--since"))
		})

		It("exits 2 where no repository is named to ask about", func() {
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(args("sync", "--since", "2026-12-01T00:00:00Z")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("--forge"))
		})
	})

	Describe("reconcile", func() {
		It("exits 0 where the records and the repository agree", func() {
			stubGH("[]")
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(append(forgeArgs(), "reconcile")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
			Expect(got.stdout).To(ContainSubstring("agree"))
		})

		It("exits 1 on a finding at error severity, naming it", func() {
			stubGH(mergedPR(77, "2026-12-05T10:00:00Z", "a change naming no task\n"))
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(append(forgeArgs(), "reconcile")...)
			Expect(got.code).To(Equal(1), "error: %v", got.err)
			Expect(got.stdout).To(ContainSubstring("unattributed"))
			Expect(got.stdout).To(ContainSubstring("jhoblitt/rgw-go#77"))
		})

		It("exits 1 where it had nothing to check at all", func() {
			stubGH("[]")
			// A config whose plans match no file: a reconciliation over an
			// empty board would otherwise report nothing wrong, which reads
			// as success.
			bare := bareRepo()
			bareAt := []string{"--repo", bare, "--ref", "main", "--actor", "the specs", "--log-level", "error"}
			Expect(invoke(append(bareAt, "register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(append(bareAt,
				"reconcile", "--forge", "jhoblitt/rgw-go", "--since", "2026-12-01T00:00:00Z")...)
			Expect(got.code).To(Equal(1), "error: %v", got.err)
			Expect(got.stdout).To(ContainSubstring("vacuous"))
			Expect(got.stdout).To(ContainSubstring("finding nothing to check is not finding nothing wrong"))
		})

		It("exits 2 where no boundary bounds it", func() {
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(args("reconcile", "--forge", "jhoblitt/rgw-go")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
		})

		It("writes no event", func() {
			stubGH("[]")
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))
			before := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))

			Expect(invoke(append(forgeArgs(), "reconcile")...).code).To(Equal(0))
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before))
		})
	})

	Describe("check", func() {
		// body writes a pull-request body for the check to read.
		body := func(text string) string {
			path := filepath.Join(GinkgoT().TempDir(), "body.md")
			Expect(os.WriteFile(path, []byte(text), 0o600)).To(Succeed())
			return path
		}

		BeforeEach(func() {
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))
			Expect(invoke(args("register", "S2", "another title")...).code).To(Equal(0))
		})

		It("passes a body naming a task somebody has started", func() {
			Expect(invoke(args("claim", "S1")...).code).To(Equal(0))

			got := invoke(args("check", "--body", body("a change\n\nTask: S1\n"))...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
		})

		It("passes a body that records the work it did instead", func() {
			got := invoke(args("check", "--body", body("a plan change\n\nTask: none (plan)\n"))...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
		})

		It("passes a Dependabot pull request, which cannot write a trailer", func() {
			got := invoke(args("check",
				"--author", "app/dependabot", "--body", body("bump a module\n"))...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
		})

		DescribeTable("refuses with 1, which is an answer and not a crash",
			func(text, expect string) {
				got := invoke(args("check", "--body", body(text))...)
				Expect(got.code).To(Equal(1), "error: %v", got.err)
				Expect(got.err.Error()).To(ContainSubstring(expect))
			},
			Entry("a body naming no task at all",
				"a change with no trailer\n", "names no task"),
			Entry("a bare none, which is the one-call fix for any red check",
				"a change\n\nTask: none\n", "category"),
			Entry("a body naming an id no definition declares",
				"a change\n\nTask: V99\n", "no definition"),
			Entry("a body naming a task nobody has started",
				"a change\n\nTask: S2\n", "nobody has started"),
			Entry("a body that both names a task and says none",
				"a change\n\nTask: S1, none (plan)\n", "both"),
		)

		It("accepts a task the migration adopted, which has no claim to show", func() {
			// Shipped and done satisfy the claim test as well as a live claim
			// does, or honesty fails the check where Task: none passes it.
			stubGH(mergedPR(42, "2026-12-05T10:00:00Z", "a change\n\nTask: S1\n"))
			Expect(invoke(append(forgeArgs(), "sync")...).code).To(Equal(0))

			got := invoke(args("check", "--body", body("a follow-up\n\nTask: S1\n"))...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
		})

		It("exits 2 where it was given no body to read", func() {
			got := invoke(args("check")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("--body"))
		})

		It("reads the body from standard input", func() {
			Expect(invoke(args("claim", "S1")...).code).To(Equal(0))

			got := invokeWithStdin("a change\n\nTask: S1\n", args("check", "--body", "-")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
		})

		It("writes no event", func() {
			before := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))
			Expect(invoke(args("check", "--body", body("a change\n\nTask: none (plan)\n"))...).code).To(Equal(0))
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before))
		})
	})
})
