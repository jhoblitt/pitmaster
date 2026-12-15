package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/cli"
	"github.com/jhoblitt/pitmaster/internal/task"
)

// The fixture is a tracked repository of its own rather than this one: a load
// reads definitions through git from a ref, so the specs need a committed
// tree, and committing one here would mean this repository's own plans.
//
// S0 carries no criteria, S1 carries criteria and no prerequisite, and S2
// waits on S1. Those three cover every answer the gates give a verb: a
// refusal nobody can fix without a force, a claim that lands, and a claim
// held by a prerequisite.
const (
	fixtureConfig = `plans:
  - plans/*.md
criteria: criteria
grammar:
  name: markdown-bold-field
  field: "Depends on:"
  id: '[A-Za-z]+-?[0-9]+[a-z]?'
`

	fixturePlan = `# Phase 2 unit S: storage

### Task S0: nobody wrote down what finishing it means

- **Depends on:** nothing.

### Task S1: criteria and no prerequisite

- **Depends on:** nothing.

### Task S2: one prerequisite

- **Depends on:** S1.
`

	fixtureCriteria = `- text: "the suite is green"
  command: ["make", "check"]
- text: "the owner has read the diff"
`
)

// trackedRepo is a repository pitmaster can read and act on: the config, one
// plan file and one criteria file, committed on main, and the event log
// branch created as `init` creates it.
//
// The log is part of the fixture because no verb but `init` creates one. A
// spec about a verb that acts on a board is not a spec about getting the
// board made, and the specs that ARE about an absent log say so by starting
// from unopenedRepo.
func trackedRepo() string {
	dir := unopenedRepo()
	_, err := task.InitLog(dir, task.BranchRef(task.DefaultBranch))
	Expect(err).NotTo(HaveOccurred())
	return dir
}

// unopenedRepo is trackedRepo before `init`: a repository pitmaster can read
// and whose log does not exist yet.
func unopenedRepo() string {
	dir := GinkgoT().TempDir()
	writeFixture(dir, ".pitmaster.yml", fixtureConfig)
	writeFixture(dir, "plans/S-storage.md", fixturePlan)
	writeFixture(dir, "criteria/S1.yml", fixtureCriteria)
	git(dir, "init", "-q", "-b", "main")
	git(dir, "add", "-A")
	git(dir, "commit", "-q", "-m", "the repository pitmaster tracks")
	return dir
}

// bareRepo is a tracked repository whose config names a plan directory that
// holds nothing: a load reads no definition from it and raises no error, which
// is the state a reconciliation has to call out rather than pass.
func bareRepo() string {
	dir := GinkgoT().TempDir()
	writeFixture(dir, ".pitmaster.yml", fixtureConfig)
	writeFixture(dir, "docs/not-a-plan.md", "# prose\n")
	git(dir, "init", "-q", "-b", "main")
	git(dir, "add", "-A")
	git(dir, "commit", "-q", "-m", "a repository with no plans")
	_, err := task.InitLog(dir, task.BranchRef(task.DefaultBranch))
	Expect(err).NotTo(HaveOccurred())
	return dir
}

func writeFixture(dir, name, body string) {
	full := filepath.Join(dir, name)
	Expect(os.MkdirAll(filepath.Dir(full), 0o750)).To(Succeed())
	Expect(os.WriteFile(full, []byte(body), 0o600)).To(Succeed())
}

// git runs one git command in dir with the host's configuration out of the
// way, so a fixture is the same repository whoever runs the suite.
func git(dir string, args ...string) string {
	cmd := exec.CommandContext(GinkgoT().Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=pitmaster specs",
		"GIT_AUTHOR_EMAIL=specs@example.invalid",
		"GIT_COMMITTER_NAME=pitmaster specs",
		"GIT_COMMITTER_EMAIL=specs@example.invalid",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	Expect(cmd.Run()).To(Succeed(), "git %s: %s", strings.Join(args, " "), stderr.String())
	return strings.TrimSpace(stdout.String())
}

// result is one invocation of the command tree: what it wrote, the error it
// returned, and the exit code that error maps to. The code is what the
// contract is about, so every spec that asserts an outcome asserts it.
type result struct {
	code   int
	stdout string
	stderr string
	err    error
}

// invoke runs the command tree the way main does, through the same two calls:
// Run for the work and ExitCode for the status it exits with.
func invoke(args ...string) result {
	return invokeWithStdin("", args...)
}

// invokeWithStdin is invoke for the verbs that read one.
func invokeWithStdin(stdin string, args ...string) result {
	var stdout, stderr bytes.Buffer
	err := cli.Run(GinkgoT().Context(), args, strings.NewReader(stdin), &stdout, &stderr)
	return result{code: cli.ExitCode(err), stdout: stdout.String(), stderr: stderr.String(), err: err}
}

var _ = Describe("the command tree", func() {
	var (
		repo string
		at   []string
	)

	BeforeEach(func() {
		repo = trackedRepo()
		// --ref is main because the fixture has no remote. The default is
		// origin/main, which is the ref a decision has to be taken against
		// and not whatever a worktree happens to hold.
		at = []string{"--repo", repo, "--ref", "main", "--actor", "the specs", "--log-level", "error"}
	})

	// args is the invocation: the persistent flags every spec needs, then
	// the verb and its own.
	args := func(rest ...string) []string {
		return append(append([]string{}, at...), rest...)
	}

	Describe("the exit-code contract", func() {
		It("exits 0 when the verb did what it was asked", func() {
			got := invoke(args("add", "S1", "criteria and no prerequisite")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
		})

		It("exits 1 when a gate refused, and says which refusals it raised", func() {
			Expect(invoke(args("add", "S0", "no criteria")...).code).To(Equal(0))

			got := invoke(args("claim", "S0")...)
			Expect(got.err).To(MatchError(task.ErrRefused))
			Expect(got.code).To(Equal(1))
			Expect(got.err.Error()).To(ContainSubstring("claim:criteria"))
		})

		DescribeTable("exits 2 when the caller asked for something malformed",
			func(rest ...string) {
				got := invoke(args(rest...)...)
				Expect(got.err).To(HaveOccurred())
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.err).NotTo(MatchError(task.ErrRefused),
					"a usage error must not read as a refusal")
			},
			Entry("a verb this binary does not have", "frobnicate", "S1"),
			Entry("a flag this binary does not have", "status", "--glitter"),
			Entry("a flag value no rendering implements", "status", "--format", "yaml"),
			Entry("add with no title", "add", "S1"),
			Entry("add with more than an id and a title", "add", "S1", "a title", "extra"),
			Entry("claim with no task", "claim"),
			Entry("a force naming a gate this binary does not have",
				"force", "frobnicate", "S1", "--reason", "r", "--overrides", "claim:criteria"),
			Entry("a release that records no reason", "unclaim", "S1"),
			Entry("a retraction that records no reason", "retract", "S1"),
		)

		It("exits 2 when a verb that writes an event is told no actor", func() {
			got := invoke("--repo", repo, "--ref", "main", "--log-level", "error", "add", "S1", "a title")
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("--actor"))
		})

		It("exits 2, not 0, when it is given no verb at all", func() {
			got := invoke(args()...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.stderr).To(ContainSubstring("Usage:"))
		})

		It("exits 0 on --help, which is a question and not a mistake", func() {
			got := invoke("--help")
			Expect(got.err).NotTo(HaveOccurred())
			Expect(got.code).To(Equal(0))
			Expect(got.stdout).To(ContainSubstring("put a task on the board"),
				"the help lists the verbs")
		})

		It("groups the verbs in the help by whether they take a task", func() {
			// A flat list of thirteen made a reader find the split out by
			// reading all thirteen, and cobra's own two verbs print under a
			// heading it invents unless they are given a group.
			got := invoke("--help")
			Expect(got.stdout).To(ContainSubstring("Working on a task:"))
			Expect(got.stdout).To(ContainSubstring("The board and the record:"))
			Expect(got.stdout).NotTo(ContainSubstring("Additional Commands"))
			Expect(strings.Index(got.stdout, "Working on a task:")).
				To(BeNumerically("<", strings.Index(got.stdout, "The board and the record:")))
		})

		It("lists every verb under a heading, cobra's own two included", func() {
			// An ungrouped verb prints under "Additional Commands", which
			// reads as a third kind of verb this tool does not have. cobra's
			// help and completion are the two that get there by default.
			got := invoke("--help")
			board := strings.Index(got.stdout, "The board and the record:")
			for _, verb := range []string{
				"add", "claim", "unclaim", "close", "retract", "force", "show",
				"init", "status", "push", "sync", "check", "reconcile", "help", "completion",
			} {
				Expect(got.stdout).To(ContainSubstring("\n  "+verb+" "), "the %s verb is listed", verb)
			}
			for _, verb := range []string{"help", "completion"} {
				Expect(strings.Index(got.stdout, "\n  "+verb+" ")).To(BeNumerically(">", board),
					"cobra's %s verb is in the second group", verb)
			}
		})

		It("keeps a failure it could not carry out apart from both of those", func() {
			// No log on the branch, which is neither a refusal nor a
			// malformed call: pitmaster could not do the work.
			at = []string{"--repo", unopenedRepo(), "--ref", "main", "--actor", "the specs", "--log-level", "error"}

			got := invoke(args("status")...)
			Expect(got.err).To(MatchError(task.ErrRefMissing))
			Expect(got.code).NotTo(Equal(0))
			Expect(got.code).NotTo(Equal(1))
			Expect(got.code).NotTo(Equal(2))
		})
	})

	Describe("status", func() {
		It("refuses to print a board when the log is missing, and says what makes one", func() {
			at = []string{"--repo", unopenedRepo(), "--ref", "main", "--actor", "the specs", "--log-level", "error"}

			got := invoke(args("status")...)
			Expect(got.err).To(MatchError(task.ErrRefMissing))
			Expect(got.code).NotTo(Equal(0))
			Expect(got.err.Error()).To(ContainSubstring("pitmaster init"),
				"a diagnosis that does not say what to run is a dead end with better wording")
			// An absent log and an empty one are different facts, and a
			// board printed for the first would be the most convincing lie
			// this tool could tell.
			Expect(got.stdout).To(BeEmpty())
		})

		It("creates no log of its own, so a second read reports the same absence", func() {
			unopened := unopenedRepo()
			at = []string{"--repo", unopened, "--ref", "main", "--actor", "the specs", "--log-level", "error"}

			Expect(invoke(args("status")...).code).NotTo(Equal(0))
			Expect(git(unopened, "branch", "--list", task.DefaultBranch)).To(BeEmpty())
		})

		It("renders a unit no definition names, rather than losing it", func() {
			Expect(invoke(args("add", "S1", "a title")...).code).To(Equal(0))

			got := invoke(args("status", "--unit", "Q", "--unit", "S")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("(no definitions)"))
			Expect(got.stdout).To(MatchRegexp(`(?m)^Q$`))
			Expect(strings.Index(got.stdout, "\nQ\n")).To(BeNumerically("<", strings.Index(got.stdout, "\nS\n")),
				"the units named are rendered in the order they were named")
		})

		It("hands the audit view the events, not only the folded states", func() {
			Expect(invoke(args("add", "S1", "a title")...).code).To(Equal(0))
			Expect(invoke(args("add", "S2", "another title")...).code).To(Equal(0))
			Expect(invoke(args("claim", "S1")...).code).To(Equal(0))

			got := invoke(args("status", "--audit", "--format", "json")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)

			var board task.Board
			Expect(json.Unmarshal([]byte(got.stdout), &board)).To(Succeed())
			Expect(board.Audit).NotTo(BeNil())
			// The folded snapshot carries no events, so an audit built from
			// it alone would report none read -- which is a clean view of a
			// log nobody looked at.
			Expect(board.Audit.Events).To(Equal(3))
		})

		It("renders the board as JSON a reader parses back", func() {
			Expect(invoke(args("add", "S1", "a title")...).code).To(Equal(0))

			got := invoke(args("status", "--format", "json")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)

			var board task.Board
			Expect(json.Unmarshal([]byte(got.stdout), &board)).To(Succeed())
			Expect(board.Totals.Tasks).To(Equal(3), "the board holds every definition")
			Expect(board.Totals.Ready).To(Equal(1), "S1 is registered, carries criteria and waits on nothing")
			Expect(board.Totals.Unregistered).To(Equal(2), "the log holds no event for S0 or S2")
		})
	})

	Describe("init", func() {
		It("creates the log branch, so a fresh repository has a board to act on", func() {
			unopened := unopenedRepo()
			at = []string{"--repo", unopened, "--ref", "main", "--actor", "the specs", "--log-level", "error"}

			got := invoke(args("init")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("created the log"))
			Expect(git(unopened, "branch", "--list", task.DefaultBranch)).NotTo(BeEmpty())
			Expect(invoke(args("status")...).code).To(Equal(0), "an empty board is a board")
		})

		It("writes no file in the tracked repository and no event", func() {
			unopened := unopenedRepo()
			at = []string{"--repo", unopened, "--ref", "main", "--actor", "the specs", "--log-level", "error"}

			Expect(invoke(args("init")...).code).To(Equal(0))
			Expect(git(unopened, "status", "--porcelain")).To(BeEmpty())

			board := invoke(args("status", "--format", "json")...)
			var b task.Board
			Expect(json.Unmarshal([]byte(board.stdout), &b)).To(Succeed())
			Expect(b.Totals.Unregistered).To(Equal(b.Totals.Tasks), "init registers nothing")
		})

		It("reports an existing log and writes nothing, so running it twice is no mistake", func() {
			before := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))

			got := invoke(args("init")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("already"))
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before))
		})

		It("takes no argument, init being the one verb that is not about a task", func() {
			Expect(invoke(args("init", "S1")...).code).To(Equal(2))
		})
	})

	Describe("add", func() {
		It("refuses on a repository with no log, naming the verb that makes one", func() {
			// A write that created the branch it could not find would turn a
			// mistyped --branch into a second, empty board beside the real
			// one, with nothing to say so.
			unopened := unopenedRepo()
			at = []string{"--repo", unopened, "--ref", "main", "--actor", "the specs", "--log-level", "error"}

			got := invoke(args("add", "S1", "a title")...)
			Expect(got.err).To(MatchError(task.ErrRefMissing))
			Expect(got.err.Error()).To(ContainSubstring("pitmaster init"))
			Expect(git(unopened, "branch", "--list", task.DefaultBranch)).To(BeEmpty())
		})

		It("writes no file, so capture costs one command and never a pull request", func() {
			got := invoke(args("add", "V42", "a task nobody has planned yet")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(git(repo, "status", "--porcelain")).To(BeEmpty())
			Expect(git(repo, "rev-parse", "main")).To(Equal(git(repo, "rev-parse", "main")))

			board := invoke(args("status", "--format", "json")...)
			Expect(board.err).NotTo(HaveOccurred(), "stderr: %s", board.stderr)
			var parsed task.Board
			Expect(json.Unmarshal([]byte(board.stdout), &parsed)).To(Succeed())
			// No definition declares V42, and the board keeps it anyway.
			Expect(parsed.Undeclared).To(HaveLen(1))
			Expect(parsed.Undeclared[0].ID).To(Equal("V42"))
		})
	})

	Describe("show", func() {
		BeforeEach(func() {
			Expect(invoke(args("add", "S1", "a title")...).code).To(Equal(0))
			Expect(invoke(args("add", "S2", "another title")...).code).To(Equal(0))
		})

		It("prints the criteria, the blockers and the heading the plan declares", func() {
			got := invoke(args("show", "S2")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("Task S2: one prerequisite"))
			Expect(got.stdout).To(ContainSubstring("S1"))
			Expect(got.stdout).To(ContainSubstring("the claim waits on"))

			brief := invoke(args("show", "S1")...)
			Expect(brief.stdout).To(ContainSubstring("the suite is green"))
			Expect(brief.stdout).To(ContainSubstring("make check"))
			Expect(brief.stdout).To(ContainSubstring("the owner has read the diff"))
		})

		It("changes nothing, so a re-dispatched implementer is never locked out of its brief", func() {
			before := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))
			Expect(invoke(args("show", "S1")...).code).To(Equal(0))
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before))
		})
	})

	Describe("claim, close and retract", func() {
		BeforeEach(func() {
			Expect(invoke(args("add", "S1", "a title")...).code).To(Equal(0))
		})

		It("claims a task and hands back its brief", func() {
			got := invoke(args("claim", "S1")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("the suite is green"), "a claim returns the brief")
		})

		It("accepts a task against evidence for every criterion", func() {
			Expect(invoke(args("claim", "S1")...).code).To(Equal(0))

			tree := git(repo, "rev-parse", "main^{tree}")
			evidence := filepath.Join(GinkgoT().TempDir(), "evidence.json")
			Expect(os.WriteFile(evidence, []byte(`[
			  {"criterion": 0, "command": ["make", "check"], "exit_code": 0, "tree": "`+tree+`"}
			]`), 0o600)).To(Succeed())

			got := invoke(args("close", "S1",
				"--evidence", evidence,
				"--attest", "1=the owner read the diff on 2026-12-11")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))

			board := invoke(args("status", "--format", "json")...)
			var parsed task.Board
			Expect(json.Unmarshal([]byte(board.stdout), &parsed)).To(Succeed())
			Expect(parsed.Totals.Done).To(Equal(1))
		})

		It("refuses a close whose evidence leaves a criterion uncovered", func() {
			Expect(invoke(args("claim", "S1")...).code).To(Equal(0))

			got := invoke(args("close", "S1", "--attest", "1=the owner read the diff")...)
			Expect(got.err).To(MatchError(task.ErrRefused))
			Expect(got.code).To(Equal(1))
			Expect(got.err.Error()).To(ContainSubstring("close:uncovered:0"))
		})

		It("exits 2 on an attestation that names no criterion", func() {
			Expect(invoke(args("claim", "S1")...).code).To(Equal(0))

			got := invoke(args("close", "S1", "--attest", "the owner read the diff")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
		})

		It("gives up a claim, which is the release verb and not a force", func() {
			Expect(invoke(args("claim", "S1")...).code).To(Equal(0))

			got := invoke(args("unclaim", "S1", "--reason", "the agent died")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(invoke(args("claim", "S1")...).code).To(Equal(0), "the task is claimable again")
		})

		It("withdraws a judgment and reports the dependents that had started", func() {
			Expect(invoke(args("add", "S2", "another title")...).code).To(Equal(0))
			Expect(invoke(args("claim", "S1")...).code).To(Equal(0))

			tree := git(repo, "rev-parse", "main^{tree}")
			evidence := filepath.Join(GinkgoT().TempDir(), "evidence.json")
			Expect(os.WriteFile(evidence, []byte(`[
			  {"criterion": 0, "command": ["make", "check"], "exit_code": 0, "tree": "`+tree+`"},
			  {"criterion": 1, "attested": "the owner read the diff"}
			]`), 0o600)).To(Succeed())
			Expect(invoke(args("close", "S1", "--evidence", evidence)...).code).To(Equal(0))

			got := invoke(args("retract", "S1", "--reason", "the suite was green for the wrong reason")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("S1"))
		})
	})

	Describe("force", func() {
		BeforeEach(func() {
			Expect(invoke(args("add", "S0", "no criteria")...).code).To(Equal(0))
		})

		DescribeTable("requires a reason and the refusal it overrides",
			func(rest ...string) {
				got := invoke(args(rest...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
			},
			Entry("the verb with neither", "force", "claim", "S0"),
			Entry("the verb with no reason", "force", "claim", "S0", "--overrides", "claim:criteria"),
			Entry("the verb with no refusal", "force", "claim", "S0", "--reason", "the plan says so"),
			Entry("the flag with neither", "claim", "S0", "--force"),
			Entry("the flag with no reason", "claim", "S0", "--force", "--overrides", "claim:criteria"),
			Entry("the flag with no refusal", "claim", "S0", "--force", "--reason", "the plan says so"),
		)

		It("records an override the gate raised, which the claim after it finds covered", func() {
			got := invoke(args("force", "claim", "S0",
				"--reason", "the criteria land in the task's own pull request",
				"--overrides", "claim:criteria")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)

			Expect(invoke(args("claim", "S0")...).code).To(Equal(0))
		})

		It("refuses an override of a refusal the gate never raised", func() {
			got := invoke(args("force", "claim", "S0",
				"--reason", "a refusal nobody raised", "--overrides", "claim:blocked:S9")...)
			Expect(got.err).To(MatchError(task.ErrRefused))
			Expect(got.code).To(Equal(1))
		})

		It("claims in one call when the flag carries both", func() {
			got := invoke(args("claim", "S0", "--force",
				"--reason", "the criteria land in the task's own pull request",
				"--overrides", "claim:criteria")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))

			board := invoke(args("status", "--format", "json")...)
			var parsed task.Board
			Expect(json.Unmarshal([]byte(board.stdout), &parsed)).To(Succeed())
			Expect(parsed.Totals.Forced).To(Equal(1))
			Expect(parsed.Totals.InProgress).To(Equal(1))
		})
	})

	// The log branch is one anybody with a push can write to, and what the
	// verbs do about a commit pitmaster did not write: a write refuses, a
	// read reports, and no flag gets past it (task/log.go, markerKey).
	Describe("a commit pitmaster did not write", func() {
		// handCommitOnLog puts a commit somebody made themselves on the head
		// of the log branch: the tip's tree, unchanged, under a message that
		// carries no marker.
		handCommitOnLog := func() string {
			logRef := task.BranchRef(task.DefaultBranch)
			tip := git(repo, "rev-parse", logRef)
			hand := git(repo, "commit-tree", tip+"^{tree}", "-p", tip, "-m", "a hand edit")
			git(repo, "update-ref", logRef, hand, tip)
			return hand
		}

		It("renders the board and still exits non-zero, so the log stays legible", func() {
			Expect(invoke(args("add", "S1", "a title")...).code).To(Equal(0))
			hand := handCommitOnLog()

			got := invoke(args("status")...)
			Expect(got.err).To(MatchError(task.ErrForeignCommit))
			Expect(got.code).To(Equal(3), "error: %v", got.err)
			Expect(got.stdout).To(ContainSubstring("S1"),
				"a board nobody can read is the worse answer for the one person who has to repair this")
			Expect(got.stderr).To(ContainSubstring(hand), "the commit to undo is named")
			Expect(got.stderr).To(ContainSubstring("force does not cover this"))
		})

		It("refuses a write, and the refusal is not a gate's", func() {
			hand := handCommitOnLog()

			got := invoke(args("add", "S2", "a title")...)
			Expect(got.err).To(MatchError(task.ErrForeignCommit))
			Expect(got.err).NotTo(MatchError(task.ErrRefused),
				"a refusal about the log's integrity is not the board saying no about a task")
			Expect(got.code).To(Equal(3), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring(hand))
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(hand),
				"the branch moved")
		})

		It("lets no force past it, which is what would make the check decorative", func() {
			Expect(invoke(args("add", "S0", "no criteria")...).code).To(Equal(0))
			hand := handCommitOnLog()

			got := invoke(args("claim", "S0", "--force",
				"--reason", "the criteria land in the task's own pull request",
				"--overrides", "claim:criteria")...)
			Expect(got.err).To(MatchError(task.ErrForeignCommit))
			Expect(got.code).To(Equal(3), "error: %v", got.err)
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(hand),
				"the force recorded itself at a head pitmaster did not write")
		})
	})

	Describe("push", func() {
		It("publishes the log and reports what the remote holds", func() {
			parent := GinkgoT().TempDir()
			git(parent, "init", "-q", "--bare", "remote.git")
			remote := filepath.Join(parent, "remote.git")
			git(repo, "remote", "add", "origin", remote)
			Expect(invoke(args("add", "S1", "a title")...).code).To(Equal(0))

			got := invoke(args("push")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			local := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))
			Expect(got.stdout).To(ContainSubstring(local))
			Expect(git(remote, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(local))
		})
	})
})
