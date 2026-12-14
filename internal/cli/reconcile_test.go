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

// mergedPR is the forge's answer about one merged pull request, in the shape
// the GraphQL query returns.
//
// lastEditedAt is null where a spec passes none, which is how the forge
// reports a body nobody has edited -- and NOT absent, which is how a lookup
// that never asked reads. task.Sync fails closed on the second, so which of
// the two this sends decides whether anything ships at all.
func mergedPR(number int, mergedAt, lastEditedAt, body string) string {
	listing := map[string]any{
		"number":       number,
		"body":         body,
		"mergedAt":     mergedAt,
		"lastEditedAt": nil,
		"mergeCommit":  map[string]string{"oid": strings.Repeat("b", 40)},
		"author":       map[string]any{"login": "jhoblitt"},
	}
	if lastEditedAt != "" {
		listing["lastEditedAt"] = lastEditedAt
	}
	data, err := json.Marshal(map[string]any{
		"data": map[string]any{
			"search": map[string]any{
				"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""},
				"nodes":    []any{listing},
			},
		},
	})
	Expect(err).NotTo(HaveOccurred())
	return string(data)
}

// twoMerged is the forge's answer about two merged pull requests, the first
// of them edited at the time given. One page, because the point is what one
// read of the window does with a mixture.
func twoMerged(edited string) string {
	first := map[string]any{
		"number":       51,
		"body":         "a change\n\nTask: S1\n",
		"mergedAt":     "2026-12-05T10:00:00Z",
		"lastEditedAt": edited,
		"mergeCommit":  map[string]string{"oid": strings.Repeat("b", 40)},
		"author":       map[string]any{"login": "jhoblitt"},
	}
	second := map[string]any{
		"number":       52,
		"body":         "another\n\nTask: S2\n",
		"mergedAt":     "2026-12-05T11:00:00Z",
		"lastEditedAt": nil,
		"mergeCommit":  map[string]string{"oid": strings.Repeat("c", 40)},
		"author":       map[string]any{"login": "jhoblitt"},
	}
	data, err := json.Marshal(map[string]any{
		"data": map[string]any{
			"search": map[string]any{
				"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""},
				"nodes":    []any{first, second},
			},
		},
	})
	Expect(err).NotTo(HaveOccurred())
	return string(data)
}

// noMerges is the forge answering that the window holds nothing.
const noMerges = `{"data":{"search":{"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[]}}}`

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
			stubGH(mergedPR(42, "2026-12-05T10:00:00Z", "", "a change\n\nTask: S1\n"))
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
			stubGH(mergedPR(42, "2026-12-05T10:00:00Z", "", "a change\n\nTask: S1\n"))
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

		// The two layers composing is the point: this lookup answers the edit
		// pair, and task.Sync is what refuses on it.
		It("records no shipment for a body that gained its trailer after the merge", func() {
			// The pull request merged naming nothing, and somebody added
			// Task: S1 to it afterwards. A shipment releases every dependent
			// whose declaration names the merged release, so attributing this
			// would not merely mint a shipment: it would unblock other tasks'
			// claim gates.
			stubGH(mergedPR(42, "2026-12-05T10:00:00Z", "2026-12-06T09:00:00Z",
				"a change\n\nTask: S1\n"))
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(append(forgeArgs(), "sync")...)
			// No shipment, and no error either: the skip is reported and the
			// run goes on. See the next spec for why that matters.
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("edited after they merged"))
			Expect(got.stdout).To(ContainSubstring("jhoblitt/rgw-go#42"))

			board := invoke(args("status", "--format", "json")...)
			var parsed task.Board
			Expect(json.Unmarshal([]byte(board.stdout), &parsed)).To(Succeed())
			Expect(parsed.Totals.Shipped).To(Equal(0))
		})

		// The cost of the refusal, which is the thing that had to be got
		// right: one pull request nobody can attribute must not cost every
		// other pull request its shipment, or anybody able to edit one merged
		// body could stop the recording of the whole record indefinitely.
		It("records every other shipment in the same window", func() {
			stubGH(twoMerged("2026-12-06T09:00:00Z"))
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))
			Expect(invoke(args("register", "S2", "another title")...).code).To(Equal(0))

			got := invoke(append(forgeArgs(), "sync")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("jhoblitt/rgw-go#52"), "S2 ships")
			Expect(got.stdout).To(ContainSubstring("jhoblitt/rgw-go#51"), "and S1's is reported as skipped")

			board := invoke(args("status", "--format", "json")...)
			var parsed task.Board
			Expect(json.Unmarshal([]byte(board.stdout), &parsed)).To(Succeed())
			Expect(parsed.Totals.Shipped).To(Equal(1))
			for _, unit := range parsed.Units {
				for _, row := range unit.Tasks {
					if row.ID == "S2" {
						Expect(row.Status).To(Equal(task.StatusShipped))
					}
					if row.ID == "S1" {
						Expect(row.Status).NotTo(Equal(task.StatusShipped))
					}
				}
			}
		})

		It("refuses rather than shipping where the forge answered nothing about edits", func() {
			// The field absent, not null: a lookup that never asked. It must
			// not read as "this body has never been edited", which ships.
			stubGH(`{"data":{"search":{"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[` +
				`{"number":43,"body":"a change\n\nTask: S1\n","mergedAt":"2026-12-05T10:00:00Z",` +
				`"mergeCommit":{"oid":"cccccccccccccccccccccccccccccccccccccccc"},` +
				`"author":{"login":"jhoblitt"}}]}}}`)
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(append(forgeArgs(), "sync")...)
			Expect(got.err).To(MatchError(ContainSubstring("neither the body")))
			Expect(got.code).NotTo(Equal(0))

			board := invoke(args("status", "--format", "json")...)
			var parsed task.Board
			Expect(json.Unmarshal([]byte(board.stdout), &parsed)).To(Succeed())
			Expect(parsed.Totals.Shipped).To(Equal(0))
		})

		It("records a shipment for a body edited before its merge, which is the ordinary flow", func() {
			stubGH(mergedPR(42, "2026-12-05T10:00:00Z", "2026-12-05T09:00:00Z",
				"a change\n\nTask: S1\n"))
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(append(forgeArgs(), "sync")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("jhoblitt/rgw-go#42"))
			Expect(got.stdout).NotTo(ContainSubstring("edited after they merged"))

			board := invoke(args("status", "--format", "json")...)
			var parsed task.Board
			Expect(json.Unmarshal([]byte(board.stdout), &parsed)).To(Succeed())
			Expect(parsed.Totals.Shipped).To(Equal(1))
		})

		It("does not un-ship a shipment it already recorded", func() {
			stubGH(mergedPR(42, "2026-12-05T10:00:00Z", "", "a change\n\nTask: S1\n"))
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))
			Expect(invoke(append(forgeArgs(), "sync")...).code).To(Equal(0))

			// Now the body is edited. The log is append-only and this control
			// decides only what is written in the first place, so the
			// shipment stays: the pull request its event already names is one
			// this sync does not look up again.
			stubGH(mergedPR(42, "2026-12-05T10:00:00Z", "2026-12-07T09:00:00Z",
				"a change\n\nTask: S1\n"))
			again := invoke(append(forgeArgs(), "sync")...)
			Expect(again.err).NotTo(HaveOccurred(), "stderr: %s", again.stderr)
			Expect(again.stdout).To(ContainSubstring("edited after they merged"),
				"and the edit is still reported")

			board := invoke(args("status", "--format", "json")...)
			var parsed task.Board
			Expect(json.Unmarshal([]byte(board.stdout), &parsed)).To(Succeed())
			Expect(parsed.Totals.Shipped).To(Equal(1))
		})
	})

	Describe("reconcile", func() {
		It("exits 0 where the records and the repository agree", func() {
			stubGH(noMerges)
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(append(forgeArgs(), "reconcile")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
			Expect(got.stdout).To(ContainSubstring("agree"))
		})

		It("exits 1 on a finding at error severity, naming it", func() {
			// A trailer naming a task on no board. A merge naming NO task is
			// not a finding at all -- see the spec below it -- so the body a
			// reconciliation is made red by is one that asserts something.
			stubGH(mergedPR(77, "2026-12-05T10:00:00Z", "", "a change\n\nTask: V99\n"))
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(append(forgeArgs(), "reconcile")...)
			Expect(got.code).To(Equal(1), "error: %v", got.err)
			Expect(got.stdout).To(ContainSubstring("absent"))
			Expect(got.stdout).To(ContainSubstring("V99"))
			Expect(got.stdout).To(ContainSubstring("jhoblitt/rgw-go#77"))
		})

		It("exits 0 on a merge that names no task, with no exception file anywhere", func() {
			// The owner's ruling of 2026-12-14, end to end and with the real
			// verb: eleven of the first consumer's merges are exactly this,
			// and every one of them used to be an error.
			stubGH(mergedPR(77, "2026-12-05T10:00:00Z", "", "a one-character typo fix\n"))
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(append(forgeArgs(), "reconcile")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
			Expect(got.stdout).To(ContainSubstring("agree"))
		})

		It("exits 1 where it had nothing to check at all", func() {
			stubGH(noMerges)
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
			stubGH(noMerges)
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))
			before := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))

			Expect(invoke(append(forgeArgs(), "reconcile")...).code).To(Equal(0))
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before))
		})

		It("reports a body edited after its merge as a skip, and not as a finding", func() {
			stubGH(mergedPR(88, "2026-12-05T10:00:00Z", "2026-12-06T09:00:00Z",
				"a change\n\nTask: S1\n"))
			Expect(invoke(args("register", "S1", "a title")...).code).To(Equal(0))

			got := invoke(append(forgeArgs(), "reconcile")...)
			// It used to be an error: merged work nobody could account for.
			// That whole class of finding is gone -- a merge nobody attributed
			// is not a defect -- so what is left is the skip itself, reported
			// as the line of output it always was.
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
			Expect(got.stdout).To(ContainSubstring("edited after they merged"))
			Expect(got.stdout).To(ContainSubstring("merged 2026-12-05T10:00:00Z, edited 2026-12-06T09:00:00Z"))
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

		// One list, one rule: task.DependencyBot is the only statement of it,
		// and both of the forge's spellings of a login answer the same. Two
		// lists was drift waiting for somebody to pass the other spelling.
		DescribeTable("reads nothing out of a dependency bot's body, a machine having composed it",
			func(author string) {
				got := invoke(args("check", "--author", author, "--body", body("bump a module\n\nTask: V99\n"))...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.code).To(Equal(0))
				Expect(got.stdout).To(ContainSubstring("exempt"))
			},
			Entry("as the forge's event spells it", "dependabot[bot]"),
			Entry("as some of gh's output spells it", "app/dependabot"),
			Entry("the account that preceded it", "dependabot-preview[bot]"),
		)

		// Leaving a body unread is a hole in every rule this check has, so it
		// is two named App logins: not a pattern over [bot], which any app
		// installed on the repository could assert anything unread behind, and
		// not a bare name, which whoever registers it could.
		//
		// The body names a task on no board, because an unread body and a read
		// one that names nothing are otherwise the same answer: both pass.
		DescribeTable("reads an author's body where the list does not name it, however much it looks like one",
			func(author string) {
				got := invoke(args("check", "--author", author, "--body", body("bump a module\n\nTask: V99\n"))...)
				Expect(got.code).To(Equal(1), "error: %v", got.err)
				Expect(got.stdout).To(ContainSubstring("is on this board"))
			},
			Entry("another app", "renovate[bot]"),
			Entry("a human account named for the bot", "dependabot"),
			Entry("the same in another case", "Dependabot"),
			Entry("a login that merely ends in the bot's", "notdependabot[bot]"),
		)

		// The findings are task.CheckProposal's and are printed; the error is
		// the exit code's carrier, so each entry asserts the finding a reader
		// sees as well as the 1 a script reads.
		DescribeTable("refuses with 1, which is an answer and not a crash",
			func(text, expect string) {
				got := invoke(args("check", "--body", body(text))...)
				Expect(got.code).To(Equal(1), "error: %v", got.err)
				Expect(got.stdout).To(ContainSubstring(expect))
			},
			Entry("a bare none, which says the merge was not task work and nothing about what it was",
				"a change\n\nTask: none\n", "category"),
			Entry("a body naming an id nothing declares and nobody registered",
				"a change\n\nTask: V99\n", "is on this board"),
			Entry("a body naming a task nobody has started",
				"a change\n\nTask: S2\n", "no claim on it is live"),
			Entry("a body that both names a task and says none",
				"a change\n\nTask: S1, none (plan)\n", "both"),
		)

		// The hole the hand-rolled judgment left: "has a Claimed event" is
		// satisfied by naming any started task, which makes starting a
		// blocked one free. task.CheckProposal tests the blockers.
		It("refuses a pull request against a task claimed while a prerequisite is open", func() {
			Expect(invoke(args("claim", "S1")...).code).To(Equal(0))
			// Two overrides, because the gate raises two: S2 waits on S1 and
			// carries no criteria. Each force names one refusal, which is
			// what makes an override as narrow as the reason for it.
			for _, refusal := range []string{"claim:blocked:S1", "claim:criteria"} {
				Expect(invoke(args("force", "claim", "S2",
					"--reason", "to reach the blocked state this check has to refuse",
					"--overrides", refusal)...).code).To(Equal(0), refusal)
			}
			Expect(invoke(args("claim", "S2")...).code).To(Equal(0))

			got := invoke(args("check", "--body", body("a change\n\nTask: S2\n"))...)
			Expect(got.code).To(Equal(1), "error: %v", got.err)
			Expect(got.stdout).To(ContainSubstring("waits on S1"))
		})

		It("accepts a task the migration adopted, which has no claim to show", func() {
			// Shipped and done satisfy the claim test as well as a live claim
			// does, or honesty fails the check where Task: none passes it.
			stubGH(mergedPR(42, "2026-12-05T10:00:00Z", "", "a change\n\nTask: S1\n"))
			Expect(invoke(append(forgeArgs(), "sync")...).code).To(Equal(0))

			got := invoke(args("check", "--body", body("a follow-up\n\nTask: S1\n"))...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
		})

		// The dependency-line lint. Nothing reached task.CheckPlans before
		// --base: without it the one-time cleanup of the declarations decays
		// at about the rate it was cleaned.
		Describe("--base, the dependency-line lint", func() {
			// introduce adds a task whose declaration names an id nothing
			// declares, in a commit of its own, so that main is the head and
			// main~1 the merge base.
			introduce := func() {
				writeFixture(repo, "plans/S-storage.md", fixturePlan+`
### Task S3: a prerequisite nothing declares

- **Depends on:** V99.
`)
				git(repo, "add", "-A")
				git(repo, "commit", "-q", "-m", "a declaration nobody can resolve")
			}

			It("refuses a declaration the head introduces", func() {
				Expect(invoke(args("claim", "S1")...).code).To(Equal(0))
				introduce()

				got := invoke(args("check", "--base", "main~1",
					"--body", body("a plan change\n\nTask: S1\n"))...)
				Expect(got.code).To(Equal(1), "error: %v", got.err)
				Expect(got.stdout).To(ContainSubstring("unknown"))
				Expect(got.stdout).To(ContainSubstring("V99"))
				// At error severity, whatever the kind carries elsewhere: over
				// a whole repository it is a worklist, and here it is one line
				// in one pull request with its author looking at it.
				Expect(got.stdout).To(ContainSubstring("error"))
			})

			It("passes the same head where no base is named, since the lint is the comparison", func() {
				Expect(invoke(args("claim", "S1")...).code).To(Equal(0))
				introduce()

				got := invoke(args("check", "--body", body("a plan change\n\nTask: S1\n"))...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.code).To(Equal(0))
			})

			It("passes a declaration that was already there", func() {
				Expect(invoke(args("claim", "S1")...).code).To(Equal(0))
				introduce()
				// A second commit that touches nothing: the head's findings
				// are the base's, so the pull request introduces none.
				git(repo, "commit", "-q", "--allow-empty", "-m", "a change elsewhere")

				got := invoke(args("check", "--base", "main~1",
					"--body", body("a change\n\nTask: S1\n"))...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.code).To(Equal(0))
			})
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
