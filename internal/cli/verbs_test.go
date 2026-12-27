package cli_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"github.com/jhoblitt/pitmaster/internal/cli"
	"github.com/jhoblitt/pitmaster/internal/task"
)

// The fixture is a tracked repository of its own rather than this one, and it
// holds no task definition of any kind: everything about a task lives in the
// event log, so the fixture's tree is a README and nothing else.
//
// The three tasks the specs act on are written into the log, not the tree. S0
// carries no criteria, S1 carries criteria and no dependency, and S2 waits on
// S1. Those three cover every answer the gates give a verb: a refusal nobody
// can fix without a force, a start that lands, and a start held by a
// dependency.
//
// The tasks are seeded through the package rather than through the verbs that
// write them. A fixture built by the thing under test reports a broken `add`
// as a failure in every spec that needed a board, and the verbs have specs of
// their own (define_test.go).
func seed(dir string) {
	GinkgoHelper()
	l, err := task.OpenLog(dir, task.BranchRef(task.DefaultBranch))
	Expect(err).NotTo(HaveOccurred())
	d, err := task.FoldLog(l)
	Expect(err).NotTo(HaveOccurred())
	Expect(task.Define(l, d,
		task.AddEvent(task.Def{
			ID: "S1", Title: "criteria and no dependency",
			Tags: map[string]string{"unit": "S"},
			Criteria: []task.Criterion{
				{Name: "suite", Text: "the suite is green", Command: "make check"},
				{Name: "diff", Text: "the owner has read the diff"},
			},
		}, "the specs", ""),
		task.AddEvent(task.Def{
			ID: "S2", Title: "one dependency",
			Tags:         map[string]string{"unit": "S"},
			Dependencies: []string{"S1"},
			Criteria:     []task.Criterion{{Name: "suite", Text: "the suite is green", Command: "make check"}},
		}, "the specs", ""),
	)).To(Succeed())
}

// trackedRepo is a repository pitmaster can act on: a committed tree, the
// event log branch created as `init` creates it, and the seeded tasks.
//
// The log is part of the fixture because no verb but `init` creates one. A
// spec about a verb that acts on a board is not a spec about getting the board
// made, and the specs that ARE about an absent log say so by starting from
// unopenedRepo.
func trackedRepo() string {
	dir := unopenedRepo()
	_, err := task.InitLog(dir, task.BranchRef(task.DefaultBranch))
	Expect(err).NotTo(HaveOccurred())
	seed(dir)
	return dir
}

// unopenedRepo is trackedRepo before `init`: a repository whose log does not
// exist yet.
func unopenedRepo() string {
	dir := GinkgoT().TempDir()
	writeFixture(dir, "README.md", "the repository pitmaster tracks\n")
	git(dir, "init", "-q", "-b", "main")
	git(dir, "add", "-A")
	git(dir, "commit", "-q", "-m", "the repository pitmaster tracks")
	return dir
}

// barePublished is a bare repository to publish a board to.
func barePublished() string {
	GinkgoHelper()
	parent := GinkgoT().TempDir()
	git(parent, "init", "-q", "--bare", "remote.git")
	return filepath.Join(parent, "remote.git")
}

// cloneOfPublished publishes repo's board on branch and clones it: what a
// second person has before `pull`, a tracking ref and no log branch. The
// remote is gone by the time the clone is handed back, so nothing a spec does
// in it can be answered from the network.
func cloneOfPublished(repo, branch string) string {
	GinkgoHelper()
	remote := barePublished()
	git(repo, "push", "-q", remote, task.BranchRef(task.DefaultBranch)+":"+task.BranchRef(branch))
	clone := filepath.Join(GinkgoT().TempDir(), "clone")
	git(filepath.Dir(clone), "clone", "-q", remote, clone)
	Expect(os.RemoveAll(remote)).To(Succeed())
	return clone
}

// emptyRepo is a tracked repository whose log holds no task at all, which is
// the state a reconciliation has to call out rather than pass.
func emptyRepo() string {
	dir := unopenedRepo()
	_, err := task.InitLog(dir, task.BranchRef(task.DefaultBranch))
	Expect(err).NotTo(HaveOccurred())
	return dir
}

func writeFixture(dir, name, body string) {
	full := filepath.Join(dir, name)
	Expect(os.MkdirAll(filepath.Dir(full), 0o750)).To(Succeed())
	Expect(os.WriteFile(full, []byte(body), 0o600)).To(Succeed())
}

// listedVerbs is every verb the root's help lists, under either heading.
func listedVerbs(help string) []string {
	var verbs []string
	listing := false
	for line := range strings.SplitSeq(help, "\n") {
		switch {
		case line == "Working on a task:" || line == "The board and the record:":
			listing = true
		case strings.TrimSpace(line) == "":
			listing = false
		case listing:
			verbs = append(verbs, strings.Fields(line)[0])
		}
	}
	return verbs
}

// lastEvent is the newest event a repository's log holds about a task, which is
// where a reason is recorded and the only place it is kept.
func lastEvent(repo, id string) task.Event {
	GinkgoHelper()
	l, err := task.OpenLog(repo, task.BranchRef(task.DefaultBranch))
	Expect(err).NotTo(HaveOccurred())
	events, err := l.Read()
	Expect(err).NotTo(HaveOccurred())
	last, found := task.Event{}, false
	for _, e := range events {
		if task.SameID(e.Task, id) {
			last, found = e, true
		}
	}
	Expect(found).To(BeTrue(), "the log holds an event about %s", id)
	return last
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
		at = []string{"--repo", repo, "--actor", "the specs", "--log-level", "error"}
	})

	// args is the invocation: the persistent flags every spec needs, then the
	// verb and its own.
	args := func(rest ...string) []string {
		return append(append([]string{}, at...), rest...)
	}

	// boardOf is the board as a caller of --output yaml reads it.
	boardOf := func(rest ...string) task.Listing {
		GinkgoHelper()
		got := invoke(args(append([]string{"status", "--output", "yaml"}, rest...)...)...)
		Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
		var listing task.Listing
		Expect(yaml.Unmarshal([]byte(got.stdout), &listing)).To(Succeed())
		return listing
	}

	Describe("the exit-code contract", func() {
		It("exits 0 when the verb did what it was asked", func() {
			got := invoke(args("add", "V42", "a task nobody has planned yet")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
		})

		It("exits 1 when a gate refused, and says which refusals it raised", func() {
			Expect(invoke(args("add", "S0", "no criteria")...).code).To(Equal(0))

			got := invoke(args("start", "S0")...)
			Expect(got.err).To(MatchError(task.ErrRefused))
			Expect(got.code).To(Equal(1))
			Expect(got.err.Error()).To(ContainSubstring("(incomplete)"))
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
			Entry("a flag value no rendering implements", "status", "--output", "json"),
			Entry("add with no title", "add", "S1"),
			Entry("add with more than an id and a title", "add", "S1", "a title", "extra"),
			Entry("start with no task", "start"),
			Entry("the force verb, which this binary no longer has",
				"force", "S1", "--reason", "r", "--overrides", "incomplete"),
			Entry("a stop that records no reason", "stop", "S1"),
			Entry("a retraction that records no reason", "retract", "S1"),
			Entry("a removal that records no reason", "remove", "S2"),
			Entry("a removal whose reason is blank", "remove", "S2", "--reason", "  "),
			Entry("a removal of a task the board does not hold", "remove", "S9", "--reason", "r"),
			Entry("a removal of two tasks", "remove", "S1", "S2", "--reason", "r"),
			Entry("a restore that records no reason", "restore", "S2"),
			Entry("a restore whose reason is blank", "restore", "S2", "--reason", "  "),
			Entry("a restore of a task the board does not hold", "restore", "S9", "--reason", "r"),
		)

		DescribeTable("exits 2 when a verb that writes an event is told no actor",
			func(rest ...string) {
				got := invoke(append([]string{"--repo", repo, "--log-level", "error"}, rest...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.err.Error()).To(ContainSubstring("--actor"))
			},
			Entry("add", "add", "V42", "a title"),
			Entry("remove", "remove", "S2", "--reason", "r"),
			Entry("restore", "restore", "S2", "--reason", "r"),
		)

		It("exits 2, not 0, when it is given no verb at all", func() {
			got := invoke(args()...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.stderr).To(ContainSubstring("Usage:"))
		})

		// The usage asserted is the reached command's own line, because the
		// tree's usage answers a caller who left the id off show with every
		// verb there is and not with the one they named.
		DescribeTable("prints how the command it reached is called when the call was typed wrong",
			func(usage string, rest ...string) {
				got := invoke(args(rest...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.stderr).To(ContainSubstring(usage))
				Expect(got.stdout).To(BeEmpty(), "usage is a diagnostic, not what a verb answered")
			},
			Entry("a verb given no task", "pitmaster show <id> [flags]", "show"),
			Entry("a flag the verb does not have", "pitmaster status [flags]", "status", "--glitter"),
			Entry("a verb this binary does not have", "pitmaster [command]", "frobnicate", "S1"),
			// cobra passes the three below, and the verb is what finds them.
			Entry("add given nothing, which parses because -f is its other form",
				"pitmaster add <id> <title> [flags]", "add"),
			Entry("a flag the verb cannot act without", "pitmaster stop <id> [flags]", "stop", "S1"),
			Entry("a value the root refuses before the verb runs",
				"pitmaster status [flags]", "--log-format", "yaml", "status"),
		)

		// The verbs are read out of the help rather than listed here, so one
		// added later is asked without anybody remembering to name it.
		It("prints a verb's own usage for every verb the help lists", func() {
			help := invoke("--help")
			Expect(help.err).NotTo(HaveOccurred())
			verbs := listedVerbs(help.stdout)
			Expect(verbs).To(ContainElements("add", "show", "status", "reconcile", "help", "completion"),
				"the help was read for its verbs")

			for _, verb := range verbs {
				got := invoke(args(verb, "--glitter")...)
				Expect(got.code).To(Equal(2), "%s: %v", verb, got.err)
				Expect(got.stderr).To(ContainSubstring("Usage:\n  pitmaster "+verb+" "), "the %s verb", verb)
			}
		})

		// The usage describes the command line. Where that was typed right,
		// what is wrong is a file or the board, and the usage of a command
		// that was called correctly answers neither.
		DescribeTable("prints no usage when the call was typed right",
			func(code int, call func() []string) {
				got := invoke(args(call()...)...)
				Expect(got.code).To(Equal(code), "error: %v", got.err)
				Expect(got.stderr).NotTo(ContainSubstring("Usage:"))
			},
			Entry("and a gate refused it", 1, func() []string {
				Expect(invoke(args("add", "S0", "no criteria")...).code).To(Equal(0))
				return []string{"start", "S0"}
			}),
			Entry("and the file it names does not read", 2, func() []string {
				dir := GinkgoT().TempDir()
				writeFixture(dir, "tasks.yaml", "][\n")
				return []string{"add", "-f", filepath.Join(dir, "tasks.yaml")}
			}),
			Entry("and the board already holds the id it states", 2, func() []string {
				Expect(invoke(args("add", "S0", "once")...).code).To(Equal(0))
				return []string{"add", "S0", "twice"}
			}),
		)

		It("exits 0 on --help, which is a question and not a mistake", func() {
			got := invoke("--help")
			Expect(got.err).NotTo(HaveOccurred())
			Expect(got.code).To(Equal(0))
			Expect(got.stdout).To(ContainSubstring("put a task on the board"),
				"the help lists the verbs")
		})

		It("groups the verbs in the help by whether they take a task", func() {
			got := invoke("--help")
			Expect(got.stdout).To(ContainSubstring("Working on a task:"))
			Expect(got.stdout).To(ContainSubstring("The board and the record:"))
			Expect(got.stdout).NotTo(ContainSubstring("Additional Commands"))
			Expect(strings.Index(got.stdout, "Working on a task:")).
				To(BeNumerically("<", strings.Index(got.stdout, "The board and the record:")))
		})

		It("lists every verb under a heading, cobra's own two included", func() {
			got := invoke("--help")
			board := strings.Index(got.stdout, "The board and the record:")
			for _, verb := range []string{
				"add", "start", "stop", "record", "close", "retract", "remove", "restore", "show",
				"history", "depend", "undepend", "criteria", "tag", "untag",
				"init", "status", "push", "pull", "sync", "check", "reconcile", "help", "completion",
			} {
				Expect(got.stdout).To(ContainSubstring("\n  "+verb+" "), "the %s verb is listed", verb)
			}
			for _, verb := range []string{"help", "completion"} {
				Expect(strings.Index(got.stdout, "\n  "+verb+" ")).To(BeNumerically(">", board),
					"cobra's %s verb is in the second group", verb)
			}
		})

		It("keeps a failure it could not carry out apart from both of those", func() {
			// No log on the branch, which is neither a refusal nor a malformed
			// call: pitmaster could not do the work.
			at = []string{"--repo", unopenedRepo(), "--actor", "the specs", "--log-level", "error"}

			got := invoke(args("status")...)
			Expect(got.err).To(MatchError(task.ErrRefMissing))
			Expect(got.code).NotTo(Equal(0))
			Expect(got.code).NotTo(Equal(1))
			Expect(got.code).NotTo(Equal(2))
		})
	})

	Describe("status", func() {
		It("refuses to print a board when the log is missing, and says what makes one", func() {
			at = []string{"--repo", unopenedRepo(), "--actor", "the specs", "--log-level", "error"}

			got := invoke(args("status")...)
			Expect(got.err).To(MatchError(task.ErrRefMissing))
			Expect(got.code).NotTo(Equal(0))
			Expect(got.err.Error()).To(ContainSubstring("pitmaster init"),
				"a diagnosis that does not say what to run is a dead end with better wording")
			// An absent log and an empty one are different facts, and a board
			// printed for the first would be the most convincing lie this tool
			// could tell.
			Expect(got.stdout).To(BeEmpty())
		})

		It("creates no log of its own, so a second read reports the same absence", func() {
			unopened := unopenedRepo()
			at = []string{"--repo", unopened, "--actor", "the specs", "--log-level", "error"}

			Expect(invoke(args("status")...).code).NotTo(Equal(0))
			Expect(git(unopened, "branch", "--list", task.DefaultBranch)).To(BeEmpty())
		})

		It("renders a group nothing carries the tag for, rather than losing it", func() {
			got := invoke(args("status", "--group", "Q", "--group", "S")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(MatchRegexp(`(?m)^  Q  0/0  no tasks$`))
			Expect(strings.Index(got.stdout, "\n  Q ")).To(BeNumerically("<", strings.Index(got.stdout, "\n  S ")),
				"the groups named are rendered in the order they were named")

			detailed := invoke(args("status", "--detail", "--group", "Q", "--group", "S")...)
			Expect(detailed.err).NotTo(HaveOccurred(), "stderr: %s", detailed.stderr)
			Expect(detailed.stdout).To(ContainSubstring("\nQ\n  (no tasks)\n"), "it heads rows of its own as well")
			Expect(strings.Index(detailed.stdout, "\nQ\n")).To(BeNumerically("<", strings.Index(detailed.stdout, "\nS\n")),
				"and the rows keep the order the groups were named in")
		})

		It("groups by any tag the caller names", func() {
			byUnit := invoke(args("status", "--group-by", "unit")...)
			Expect(byUnit.err).NotTo(HaveOccurred(), "stderr: %s", byUnit.stderr)
			Expect(byUnit.stdout).To(MatchRegexp(`(?m)^  S  0/2  `))

			byArea := invoke(args("status", "--group-by", "area")...)
			Expect(byArea.err).NotTo(HaveOccurred(), "stderr: %s", byArea.stderr)
			Expect(byArea.stdout).To(MatchRegexp(`(?m)^  \(untagged\)  0/2  `),
				"the seeded tasks carry no area tag")
		})

		It("refuses a grouping with the rendering that is not grouped", func() {
			for _, grouping := range [][]string{{"--group-by", "area"}, {"--group", "S"}} {
				got := invoke(args(append([]string{"status", "--output", "yaml"}, grouping...)...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.stdout).To(BeEmpty(),
					"a flag pitmaster cannot act on is refused rather than ignored")
			}
		})

		// A tag names which tasks are being asked about, which is a different
		// question from how they are laid out, so both renderings answer it.
		Describe("--tag", func() {
			BeforeEach(func() {
				Expect(invoke(args("add", "T-9", "another unit", "--tag", "unit=T")...).code).To(Equal(0))
				Expect(invoke(args("tag", "S1", "area=tooling")...).code).To(Equal(0))
			})

			It("narrows the board to the tasks carrying the tag", func() {
				listing := boardOf("--tag", "unit=S")
				ids := make([]string, 0, len(listing.Tasks))
				for _, row := range listing.Tasks {
					ids = append(ids, row.ID)
				}
				Expect(ids).To(Equal([]string{"S1", "S2"}))
				Expect(listing.Totals.Tasks).To(Equal(2), "the counts are the counts of what was asked for")
			})

			It("ANDs every pair it was given", func() {
				Expect(boardOf("--tag", "unit=S", "--tag", "area=tooling").Tasks).To(HaveLen(1))
				Expect(boardOf("--tag", "unit=T", "--tag", "area=tooling").Tasks).To(BeEmpty())
			})

			It("narrows the picture a person reads as well", func() {
				got := invoke(args("status", "--detail", "--tag", "unit=T")...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.stdout).To(ContainSubstring("T-9"))
				Expect(got.stdout).NotTo(ContainSubstring("S1"))
			})

			It("answers an empty board rather than refusing, nothing carrying the tag", func() {
				got := invoke(args("status", "--tag", "unit=Q")...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.code).To(Equal(0))
				Expect(boardOf("--tag", "unit=Q").Totals.Tasks).To(Equal(0))
			})

			It("refuses a pair that is not one, and a key given twice", func() {
				Expect(invoke(args("status", "--tag", "unit")...).code).To(Equal(2))
				Expect(invoke(args("status", "--tag", "unit=S", "--tag", "unit=T")...).code).To(Equal(2),
					"a task carries one value per key, so two would select nothing at all")
			})
		})

		It("carries every task's own tags, so a caller groups them itself", func() {
			tags := map[string]map[string]string{}
			for _, row := range boardOf().Tasks {
				tags[row.ID] = row.Tags
			}
			Expect(tags).To(HaveKeyWithValue("S1", map[string]string{"unit": "S"}))
			Expect(tags).To(HaveKeyWithValue("S2", map[string]string{"unit": "S"}))
		})

		// A board is a branch, and nothing in the rows says whether this copy
		// of it is the current one. Only `push` publishes, so a board written
		// here stays here until somebody remembers -- which is the state the
		// fixture, with no origin at all, is in.
		It("counts a removed task on a line of its own, and says why under --detail", func() {
			Expect(invoke(args("remove", "S2", "--reason", "S3 does it")...).code).To(Equal(0))

			got := invoke(args("status")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("0 of 1 accepted"))
			Expect(got.stdout).To(ContainSubstring("\nremoved  1 task\n\n"))

			got = invoke(args("status", "--detail")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(MatchRegexp(`(?m)^removed  1 task\n  S2  .+  S3 does it$`))

			listing := boardOf()
			Expect(listing.Totals.Tasks).To(Equal(1))
			Expect(listing.Totals.Removed).To(Equal(1))
			Expect(listing.Tasks).To(ContainElement(And(HaveField("ID", "S2"), HaveField("State", task.StatusRemoved))))
		})

		Describe("how fresh it is", func() {
			// published gives the fixture an origin and publishes the log to
			// it, which is the only way a copy comes to have heard anything.
			published := func() {
				GinkgoHelper()
				parent := GinkgoT().TempDir()
				git(parent, "init", "-q", "--bare", "remote.git")
				git(repo, "remote", "add", "origin", filepath.Join(parent, "remote.git"))
				Expect(invoke(args("push")...).code).To(Equal(0))
			}

			It("says so on the board a person reads, on every board", func() {
				got := invoke(args("status")...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.stdout).To(ContainSubstring("no origin is configured"))
				Expect(got.stdout).To(ContainSubstring("sync    no shipment recorded"))
			})

			It("reports what this copy last heard, and says that is what it is", func() {
				published()

				got := invoke(args("status")...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.stdout).To(ContainSubstring("in step, as this copy last heard"))
			})

			It("reports the events this copy has not published", func() {
				published()
				Expect(invoke(args("add", "S9", "written after publishing")...).code).To(Equal(0))

				got := invoke(args("status")...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.stdout).To(ContainSubstring("1 event unpublished"))
				Expect(got.stdout).To(ContainSubstring("push publishes them"))
			})

			It("carries it to a caller as values rather than as prose", func() {
				published()
				Expect(invoke(args("add", "S9", "written after publishing")...).code).To(Equal(0))

				f := boardOf().Freshness
				Expect(f.Origin.State).To(Equal(task.OriginAhead))
				Expect(f.Origin.Unpublished).To(Equal(1))
				Expect(f.Origin.Local).NotTo(BeEmpty())
				Expect(f.Origin.LastHeard).NotTo(Equal(f.Origin.Local),
					"last_heard is what this copy last heard, which is not what it holds")
				Expect(f.Sync.Count).To(BeZero())
			})

			It("reports the log's freshness whatever the board was narrowed to", func() {
				Expect(invoke(args("add", "T-9", "another unit", "--tag", "unit=T")...).code).To(Equal(0))
				published()

				whole, narrowed := boardOf(), boardOf("--tag", "unit=S")
				Expect(narrowed.Totals.Tasks).NotTo(Equal(whole.Totals.Tasks))
				Expect(narrowed.Freshness).To(Equal(whole.Freshness),
					"narrowing a question does not change how fresh the answer is")
			})

			// The copy somebody is repairing by hand is the one most likely to
			// be the copy nothing has published, so the report prints with the
			// board rather than being lost with the refusal.
			It("prints it beside a board whose log is not whole", func() {
				logRef := task.BranchRef(task.DefaultBranch)
				tip := git(repo, "rev-parse", logRef)
				hand := git(repo, "commit-tree", tip+"^{tree}", "-p", tip, "-m", "a hand edit")
				git(repo, "update-ref", logRef, hand, tip)

				got := invoke(args("status")...)
				Expect(got.code).To(Equal(3), "error: %v", got.err)
				Expect(got.stdout).To(ContainSubstring("no origin is configured"))
			})
		})

		It("renders a board whose log declares a dependency cycle", func() {
			// Every write refuses a cycle, so this one is appended the way a
			// hand-made commit on the branch would put it there -- which the
			// design says is rendered rather than dropped. A board the tool
			// falls over on is worse than a board that says it is stuck.
			l, err := task.OpenLog(repo, task.BranchRef(task.DefaultBranch))
			Expect(err).NotTo(HaveOccurred())
			Expect(l.AppendAt(l.Tip(),
				task.DependEvent("S1", []string{"S2"}, "a hand", "a cycle nobody could have written"),
			)).To(Succeed())

			got := invoke(args("status", "--detail")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
			view := boardOf()
			Expect(view.Totals.Blocked).To(Equal(2), "every task in the loop is held")
			Expect(view.Totals.Ready).To(Equal(0))
		})

		It("renders the board as YAML a reader parses back", func() {
			listing := boardOf()
			Expect(listing.Totals.Tasks).To(Equal(2), "the board holds every task the log added")
			Expect(listing.Totals.Ready).To(Equal(1), "S1 carries criteria and waits on nothing")
			Expect(listing.Totals.Blocked).To(Equal(1), "S2 waits on S1")
		})

		It("renders for a person by default, bar and all", func() {
			got := invoke(args("status")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(HavePrefix("0 of 2 accepted (0%)\n"))
			Expect(got.stdout).To(ContainSubstring("░"), "the flood bar is a picture, not data")
			Expect(got.stdout).NotTo(ContainSubstring("totals:"))
		})

		// The rows are the part of the board that grows with it, so they are
		// asked for, and a bare status prints the summary.
		It("prints the summary alone, and the rows under it with --detail", func() {
			got := invoke(args("status")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(MatchRegexp(`(?m)^  S  0/2  ○×$`), "the row for the one group")
			Expect(got.stdout).NotTo(ContainSubstring("S1"), "a task is named in its row, and the summary has none")

			detailed := invoke(args("status", "--detail")...)
			Expect(detailed.err).NotTo(HaveOccurred(), "stderr: %s", detailed.stderr)
			Expect(detailed.stdout).To(HavePrefix(got.stdout), "the summary is the same, and first")
			Expect(detailed.stdout).To(MatchRegexp(`(?m)^S\n  ○ S1 +ready`))
			Expect(detailed.stdout).To(MatchRegexp(`(?m)^  × S2 +blocked .* waits on S1$`))
		})

		// A color repeats what a mark says, so it is a preference and never a
		// requirement: asked for outright it is drawn, and unasked it is drawn
		// only where a terminal will read it.
		Describe("--color", func() {
			It("draws the marks in color when told to, and not into something that is no terminal", func() {
				plain := invoke(args("status")...)
				Expect(plain.err).NotTo(HaveOccurred(), "stderr: %s", plain.stderr)
				Expect(plain.stdout).NotTo(ContainSubstring("\x1b"), "a buffer is not a terminal")

				colored := invoke(args("status", "--color", "always")...)
				Expect(colored.err).NotTo(HaveOccurred(), "stderr: %s", colored.stderr)
				Expect(colored.stdout).To(ContainSubstring("  S  0/2  \x1b[94m○\x1b[0m\x1b[31m×\x1b[0m\n"))

				Expect(invoke(args("status", "--color", "never")...).stdout).To(Equal(plain.stdout))
			})

			It("is read from the environment, as any flag is", func() {
				GinkgoT().Setenv("PITMASTER_COLOR", "always")

				got := invoke(args("status")...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.stdout).To(ContainSubstring("\x1b[94m○\x1b[0m"))
			})

			It("is refused where it names no answer, with how status is called", func() {
				got := invoke(args("status", "--color", "sometimes")...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.stdout).To(BeEmpty())
				Expect(got.stderr).To(ContainSubstring("Usage:\n  pitmaster status "))
				Expect(got.err).To(MatchError(ContainSubstring(`"sometimes" is none of them`)))
			})

			It("goes beside --output yaml, which is the same document under any of them", func() {
				plain := invoke(args("status", "--output", "yaml")...)
				colored := invoke(args("status", "--output", "yaml", "--color", "always")...)
				Expect(colored.err).NotTo(HaveOccurred(), "stderr: %s", colored.stderr)
				Expect(colored.stdout).To(Equal(plain.stdout))
			})

			DescribeTable("left to itself, colors a board only where a terminal will draw it",
				func(terminal bool, env map[string]string, want bool) {
					got, err := cli.ColorFor("auto", terminal, func(name string) string { return env[name] })
					Expect(err).NotTo(HaveOccurred())
					Expect(got).To(Equal(want))
				},
				Entry("a terminal", true, nil, true),
				Entry("something that is not one", false, nil, false),
				Entry("a terminal, where NO_COLOR is set to anything", true, map[string]string{"NO_COLOR": "0"}, false),
				Entry("a terminal, where NO_COLOR is set to nothing", true, map[string]string{"NO_COLOR": ""}, true),
				Entry("a terminal that draws no colors", true, map[string]string{"TERM": "dumb"}, false),
			)

			It("does as it is told whatever the terminal and the environment say", func() {
				noColor := func(string) string { return "1" }
				Expect(cli.ColorFor("always", false, noColor)).
					To(BeTrue(), "always, into no terminal and with NO_COLOR set")
				Expect(cli.ColorFor("never", true, func(string) string { return "" })).
					To(BeFalse(), "never, into a terminal with nothing set against it")
			})

			// What stands for a terminal is a character device, which the null
			// device is and a file on disk is not.
			It("takes a character device for a terminal, and nothing else", func() {
				var buffer bytes.Buffer
				Expect(cli.IsTerminal(&buffer)).To(BeFalse(), "a buffer is no file at all")

				onDisk, err := os.Create(filepath.Join(GinkgoT().TempDir(), "board"))
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(onDisk.Close)
				Expect(cli.IsTerminal(onDisk)).To(BeFalse(), "a file on disk")

				device, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(device.Close)
				Expect(cli.IsTerminal(device)).To(BeTrue(), "%s is a character device", os.DevNull)
			})
		})

		It("reads --detail from the environment, as it reads any flag", func() {
			GinkgoT().Setenv("PITMASTER_DETAIL", "true")

			got := invoke(args("status")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(MatchRegexp(`(?m)^  ○ S1 +ready`))
		})

		It("takes --detail beside --output yaml, which lists every task with or without it", func() {
			plain := invoke(args("status", "--output", "yaml")...)
			Expect(plain.stdout).To(ContainSubstring("id: S1"))

			detailed := invoke(args("status", "--output", "yaml", "--detail")...)
			Expect(detailed.err).NotTo(HaveOccurred(), "stderr: %s", detailed.stderr)
			Expect(detailed.stdout).To(Equal(plain.stdout))
		})

		It("refuses a rendering this binary does not have", func() {
			got := invoke(args("status", "--output", "json")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("no rendering is called"))
		})
	})

	Describe("graph", func() {
		It("writes Mermaid by default, which draws where this output is pasted", func() {
			got := invoke(args("graph")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
			Expect(got.stdout).To(HavePrefix("flowchart TD\n"))
			Expect(got.stdout).To(ContainSubstring(`["S1: ready"]`))
			Expect(got.stdout).To(ContainSubstring(`["S2: blocked"]`))
			Expect(got.stdout).To(ContainSubstring("%% pitmaster: 2 tasks, 1 dependency"))
		})

		It("writes DOT when asked for the other language", func() {
			got := invoke(args("graph", "--language", "dot")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(HavePrefix("digraph pitmaster {\n"))
			Expect(got.stdout).To(ContainSubstring(`[label="S1: ready"];`))
		})

		// --language and not --output, so that PITMASTER_OUTPUT -- the one key
		// every rendering verb reads, and the one the guide tells an agent to
		// set -- cannot choose this verb's language by accident.
		It("has no --output, and reads a language from the environment", func() {
			GinkgoT().Setenv("PITMASTER_OUTPUT", "yaml")
			Expect(invoke(args("graph")...).stdout).To(HavePrefix("flowchart TD\n"))

			GinkgoT().Setenv("PITMASTER_LANGUAGE", "dot")
			Expect(invoke(args("graph")...).stdout).To(HavePrefix("digraph pitmaster {\n"))
		})

		It("refuses a language it does not write, as a usage error", func() {
			got := invoke(args("graph", "--language", "svg")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("no graph language is called"))
			Expect(got.stdout).To(BeEmpty())
		})

		It("refuses a log the repository does not hold, as every reading does", func() {
			got := invoke("--repo", unopenedRepo(), "--log-level", "error", "graph")
			Expect(got.err).To(MatchError(task.ErrRefMissing))
			Expect(got.code).To(Equal(3), "error: %v", got.err)
		})
	})

	Describe("init", func() {
		It("creates the log branch, so a fresh repository has a board to act on", func() {
			unopened := unopenedRepo()
			at = []string{"--repo", unopened, "--actor", "the specs", "--log-level", "error"}

			got := invoke(args("init")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("created the log"))
			Expect(git(unopened, "branch", "--list", task.DefaultBranch)).NotTo(BeEmpty())
			Expect(invoke(args("status")...).code).To(Equal(0), "an empty board is a board")
		})

		It("writes no file in the tracked repository and no task", func() {
			unopened := unopenedRepo()
			at = []string{"--repo", unopened, "--actor", "the specs", "--log-level", "error"}

			Expect(invoke(args("init")...).code).To(Equal(0))
			Expect(git(unopened, "status", "--porcelain")).To(BeEmpty())
			Expect(boardOf().Totals.Tasks).To(Equal(0), "init adds nothing")
		})

		It("reports an existing log and writes nothing, so running it twice is no mistake", func() {
			before := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))

			got := invoke(args("init")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("already"))
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before))
		})

		// The remote is taken away before the call, so an answer that needed the
		// network would fail as one: what a clone knows is its tracking ref.
		DescribeTable("refuses in a clone that sees a published board, and creates nothing",
			func(branch string) {
				clone := cloneOfPublished(repo, branch)
				at = []string{"--repo", clone, "--actor", "the specs", "--log-level", "error", "--branch", branch}

				got := invoke(args("init")...)
				Expect(got.code).To(Equal(1), "stdout: %s, error: %v", got.stdout, got.err)
				Expect(got.err).To(MatchError(ContainSubstring("pitmaster pull")))
				Expect(got.stdout).To(BeEmpty())
				Expect(git(clone, "for-each-ref", "refs/heads")).To(BeEmpty(), "init made a second board")
			},
			Entry("on the default branch", task.DefaultBranch),
			Entry("on a branch --branch names", "other-board"),
		)

		// The answer is about the branch asked for, not about the clone.
		It("creates a board on a branch the remote publishes none on", func() {
			clone := cloneOfPublished(repo, task.DefaultBranch)
			got := invoke("--repo", clone, "--log-level", "error", "--branch", "other-board", "init")
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("created the log on other-board"))
		})

		It("reports the log a clone has already taken, and exits 0", func() {
			git(repo, "remote", "add", "origin", barePublished())
			Expect(invoke(args("push")...).code).To(Equal(0))
			held := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))

			got := invoke(args("init")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("the log is already on " + task.DefaultBranch + ", at " + held + "\n"))
		})

		It("takes no argument, init being the one verb that is not about a task", func() {
			Expect(invoke(args("init", "S1")...).code).To(Equal(2))
		})
	})

	Describe("add", func() {
		It("refuses on a repository with no log, naming the verb that makes one", func() {
			// A write that created the branch it could not find would turn a
			// mistyped --branch into a second, empty board beside the real one,
			// with nothing to say so.
			unopened := unopenedRepo()
			at = []string{"--repo", unopened, "--actor", "the specs", "--log-level", "error"}

			got := invoke(args("add", "S1", "a title")...)
			Expect(got.err).To(MatchError(task.ErrRefMissing))
			Expect(got.err.Error()).To(ContainSubstring("pitmaster init"))
			Expect(git(unopened, "branch", "--list", task.DefaultBranch)).To(BeEmpty())
		})

		// Every verb but init opens the log through one door, so a reader, a
		// writer and push stand for the rest.
		DescribeTable("names pull and not init where the clone sees a published board",
			func(rest ...string) {
				clone := cloneOfPublished(repo, task.DefaultBranch)
				at = []string{"--repo", clone, "--actor", "the specs", "--log-level", "error"}

				got := invoke(args(rest...)...)
				Expect(got.err).To(MatchError(task.ErrRefMissing))
				Expect(got.code).To(Equal(3))
				Expect(got.err.Error()).To(ContainSubstring("pitmaster pull"))
				Expect(got.err.Error()).NotTo(ContainSubstring("pitmaster init"))
			},
			Entry("status", "status"),
			Entry("add", "add", "S9", "a title"),
			Entry("push", "push"),
		)

		It("writes no file, so capture costs one command and never a pull request", func() {
			got := invoke(args("add", "V42", "a task nobody has planned yet")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(git(repo, "status", "--porcelain")).To(BeEmpty())

			view := boardOf()
			Expect(view.Totals.Tasks).To(Equal(3))
			Expect(view.Totals.Draft).To(Equal(1), "V42 carries no criteria yet")
		})

		It("refuses a second task with one id, compared without regard to case", func() {
			got := invoke(args("add", "s1", "the same id in another case")...)
			Expect(got.err).To(MatchError(ContainSubstring("already holds S1")))
			Expect(got.code).NotTo(Equal(0))
		})
	})

	Describe("show", func() {
		// shownOf is one task as a caller of show reads it, which is YAML
		// because that is what show emits when nobody says otherwise.
		shownOf := func(rest ...string) task.Task {
			GinkgoHelper()
			got := invoke(args(append([]string{"show"}, rest...)...)...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			var shown task.Task
			Expect(yaml.Unmarshal([]byte(got.stdout), &shown)).To(Succeed())
			return shown
		}

		It("emits YAML by default: the state, the dependencies and the criteria", func() {
			shown := shownOf("S2")
			Expect(shown.ID).To(Equal("S2"))
			Expect(shown.State).To(Equal(task.StatusBlocked))
			Expect(shown.Dependencies).To(Equal([]task.Dependency{{ID: "S1", State: task.StatusReady}}))
			Expect(shown.BlockedOn).To(Equal([]string{"S1"}))

			s1 := shownOf("S1")
			Expect(s1.Criteria).To(HaveLen(2))
			Expect(s1.Criteria[0].Name).To(Equal("suite"))
			Expect(s1.Criteria[0].Text).To(Equal("the suite is green"))
			Expect(s1.Criteria[0].Command).To(Equal("make check"))
			Expect(s1.Criteria[0].Answered).To(BeFalse())
		})

		It("emits only the settable subset under --spec, and that is what add reads", func() {
			got := invoke(args("show", "S1", "--spec")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)

			var def task.Def
			dec := yaml.NewDecoder(strings.NewReader(got.stdout))
			dec.KnownFields(true)
			Expect(dec.Decode(&def)).To(Succeed(), "the subset round-trips")
			Expect(def.ID).To(Equal("S1"))
			Expect(def.Criteria).To(HaveLen(2))
			Expect(got.stdout).NotTo(ContainSubstring("state:"))
			Expect(got.stdout).NotTo(ContainSubstring("answered:"))
		})

		It("emits what add refuses without --spec, which is why the output does not round-trip", func() {
			got := invoke(args("show", "S1")...)
			var def task.Def
			dec := yaml.NewDecoder(strings.NewReader(got.stdout))
			dec.KnownFields(true)
			Expect(dec.Decode(&def)).To(MatchError(ContainSubstring("state")))
		})

		It("refuses --spec for a task the board does not hold, naming the verb that answers", func() {
			got := invoke(args("show", "NOPE", "--spec")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("no task"))
			Expect(got.stdout).To(BeEmpty())
		})

		It("refuses --spec with the rendering add does not read", func() {
			got := invoke(args("show", "S1", "--spec", "--output", "text")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.stdout).To(BeEmpty())
		})

		It("prints the brief under --output text, refusals and all", func() {
			got := invoke(args("show", "S2", "--output", "text")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("waits on"))

			brief := invoke(args("show", "S1", "--output", "text")...)
			Expect(brief.stdout).To(ContainSubstring("the suite is green"))
			Expect(brief.stdout).To(ContainSubstring("make check"))
			Expect(brief.stdout).To(ContainSubstring("the owner has read the diff"))
			Expect(brief.stdout).To(ContainSubstring("unanswered"))
		})

		// S1 carries one criterion a command could settle and one nothing but
		// somebody's judgment could, and before this the brief rendered the two
		// identically: `[answered against <tree>]` on each, with a `$` line under
		// one of them that a reader has to notice the absence of.
		It("marks each criterion with what kind of obligation it is", func() {
			got := invoke(args("show", "S1", "--output", "text")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring(`"the suite is green"  [command, unanswered]`))
			Expect(got.stdout).To(ContainSubstring(`"the owner has read the diff"  [judgment, unanswered]`))
		})

		// The case the reporting agent described: a criterion that names a
		// command, answered by somebody's own eye. The word does not move,
		// because it is what the criterion ASKS; what it got is in the evidence,
		// which this rendering does not carry and never claims to.
		It("calls an attested answer to a command criterion answered, and the criterion a command one", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			Expect(invoke(args("record", "S1", "--attest", "suite=I read the suite's last run")...).code).To(Equal(0))

			got := invoke(args("show", "S1", "--output", "text")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring(`"the suite is green"  [command, answered]`))
			Expect(got.stdout).NotTo(ContainSubstring("I read the suite's last run"),
				"the evidence is history's, and the brief must not summarize it")
		})

		It("says that pitmaster ran no command, wherever a command could have settled one", func() {
			got := invoke(args("show", "S1", "--output", "text")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring(
				"pitmaster ran no command: an answer is whatever was recorded, and history S1 prints it"))

			// A task whose every criterion is somebody's judgment has no such
			// inference available to make, so the line is not printed: its
			// absence restates the `judgment` rows above it rather than saying
			// anything at all about an answer.
			Expect(invoke(args("add", "J-1", "a task no command could settle")...).code).To(Equal(0))
			Expect(invoke(args("criteria", "J-1", "--name", "read",
				"--text", "the owner has read it")...).code).To(Equal(0))

			judged := invoke(args("show", "J-1", "--output", "text")...)
			Expect(judged.err).NotTo(HaveOccurred(), "stderr: %s", judged.stderr)
			Expect(judged.stdout).To(ContainSubstring("[judgment, unanswered]"))
			Expect(judged.stdout).NotTo(ContainSubstring("pitmaster ran no command"))
		})

		// The brief is the document somebody decides what to do next from, and
		// the command under a criterion is a line to copy and run. It is also
		// the only rendering for a person that carries one at all: `history`
		// prints a criterion's name and never its command.
		It("carries a criterion's text and its command whole, however long they are", func() {
			const command = "/home/dana/github/app/.claude/worktrees/long-enough/hack/ctrl/gobuild.sh go test -race -count=1 ./internal/store/..."
			const text = "the migration adds the column, the store reads it, and it reverses on a table with a hundred million rows in it"
			Expect(len(command)).To(BeNumerically(">", 96), "the fixture does not outrun the bound it is about")
			Expect(len(text)).To(BeNumerically(">", 96), "the fixture does not outrun the bound it is about")

			Expect(invoke(args("criteria", "S1", "--name", "ported",
				"--text", text, "--command", command)...).code).To(Equal(0))

			got := invoke(args("show", "S1", "--output", "text")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("$ \"" + command + "\"\n"))
			Expect(got.stdout).To(ContainSubstring("\"" + text + "\"  [command, unanswered]"))
			Expect(got.stdout).NotTo(ContainSubstring("(truncated)"))
		})

		// Every line of the brief's own states the task, and a reader deciding
		// what to do next needs the statement rather than its first 96 bytes.
		// The board's columns and the gate lines keep the bound: those are
		// lists, and what a row of one elides is readable here.
		It("carries the title and the claimant whole on the brief's own lines", func() {
			const title = "the events table gets a version column, the store reads it, and the backfill walks every shard in order"
			const actor = "the-implementer-the-orchestrator-dispatched-onto-this-task-on-the-fifteenth-of-december-2026-at-noon"
			Expect(len(title)).To(BeNumerically(">", 96), "the fixture does not outrun the bound it is about")
			Expect(len(actor)).To(BeNumerically(">", 96), "the fixture does not outrun the bound it is about")

			Expect(invoke(args("add", "T-9", title)...).code).To(Equal(0))
			Expect(invoke(args("criteria", "T-9", "--name", "done", "--text", "it is done")...).code).To(Equal(0))
			Expect(invoke(args("start", "T-9", "--actor", actor)...).code).To(Equal(0))

			got := invoke(args("show", "T-9", "--output", "text")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("  title     \"" + title + "\"\n"))
			Expect(got.stdout).To(ContainSubstring("  claimant  \"" + actor + "\"\n"))
		})

		// A gate line is one sentence of a list and stays bounded, so a long
		// text is elided there -- and the name an override records sits after
		// the value, where the cut cannot reach it. That is also what makes the
		// criteria block above it load-bearing: the elided text is readable
		// there and nowhere else in this rendering.
		It("elides a long refusal without taking the name an override records with it", func() {
			const text = "the migration adds the column, the store reads it, and it reverses on a table with a hundred million rows in it"

			Expect(invoke(args("criteria", "S1", "--name", "ported", "--text", text)...).code).To(Equal(0))

			got := invoke(args("show", "S1", "--output", "text")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			refusal := ""
			for line := range strings.SplitSeq(got.stdout, "\n") {
				if strings.Contains(line, "(uncovered:ported)") {
					refusal = line
				}
			}
			Expect(refusal).To(HaveSuffix(" (uncovered:ported)"))
			Expect(refusal).To(ContainSubstring("…"), "the fixture does not reach the bound")
		})

		// A tag is not a field. A line per tag put `unit` in the very column
		// `title` and `claimant` occupy, so a reader of `  unit      "S"` had
		// nothing to tell a label somebody invented from one the tool defines
		// -- where the YAML says it correctly, under `tags:`.
		It("labels the tags as tags in the brief, as the YAML groups them", func() {
			got := invoke(args("show", "S1", "--output", "text")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("  tags      unit=\"S\"\n"))
			Expect(got.stdout).NotTo(ContainSubstring("\n  unit "),
				"a tag must not read as a field of its own")
		})

		It("finds a task under either case of its id, and echoes the defined spelling", func() {
			// A board holds one task under one spelling, and a rendering that
			// echoed the query back is how a reader comes to believe there are
			// two. In YAML that is not cosmetic: an id that does not match the
			// board's, fed to anything keyed on ids, is a second apparent task.
			Expect(shownOf("s1").ID).To(Equal("S1"))
			Expect(shownOf("s1").Title).To(Equal("criteria and no dependency"))

			of := invoke(args("show", "s1", "--spec")...)
			Expect(of.err).NotTo(HaveOccurred(), "stderr: %s", of.stderr)
			Expect(of.stdout).To(HavePrefix("id: S1\n"))

			brief := invoke(args("show", "s1", "--output", "text")...)
			Expect(brief.err).NotTo(HaveOccurred(), "stderr: %s", brief.stderr)
			Expect(strings.SplitN(brief.stdout, "\n", 2)[0]).To(Equal("S1  ready"))
		})

		It("names a dependency and what holds a task by the board's own spellings", func() {
			shown := shownOf("s2")
			Expect(shown.Dependencies).To(Equal([]task.Dependency{{ID: "S1", State: task.StatusReady}}))
			Expect(shown.BlockedOn).To(Equal([]string{"S1"}))
		})

		It("changes nothing, so a re-dispatched implementer is never locked out of its brief", func() {
			before := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))
			Expect(invoke(args("show", "S1")...).code).To(Equal(0))
			Expect(invoke(args("show", "S1", "--output", "text")...).code).To(Equal(0))
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before))
		})
	})

	Describe("start, record, close and retract", func() {
		// The results file, in the shape the design states: `results:` holding
		// one entry per criterion, each naming the criterion, optionally the
		// tree it ran against, and a data map pitmaster stores and never reads.
		// One file, read by `record` and by `close -f` alike.
		resultsFile := func(body string) string {
			GinkgoHelper()
			path := filepath.Join(GinkgoT().TempDir(), "results.yaml")
			Expect(os.WriteFile(path, []byte(body), 0o600)).To(Succeed())
			return path
		}

		// suiteResult is an answer to S1's `suite` criterion against a tree the
		// fixture holds, which is what makes the answer checkable.
		suiteResult := func() string {
			GinkgoHelper()
			return resultsFile("results:\n  - criterion: suite\n    tree: " +
				git(repo, "rev-parse", "main^{tree}") + "\n    data:\n      exit: 0\n")
		}

		It("starts a task and hands back its brief", func() {
			got := invoke(args("start", "S1")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("the suite is green"), "a start returns the brief")
		})

		It("refuses to start a task whose dependency is not done, naming it", func() {
			got := invoke(args("start", "S2")...)
			Expect(got.err).To(MatchError(task.ErrRefused))
			Expect(got.err.Error()).To(ContainSubstring("blocked:S1"))
		})

		It("accepts a task against an answer to every criterion", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))

			tree := git(repo, "rev-parse", "main^{tree}")
			results := resultsFile(`
results:
  - criterion: suite
    tree: ` + tree + `
    data:
      exit: 0
      tail: |
        ok  ./...  4.1s
`)
			got := invoke(args("close", "S1",
				"-f", results,
				"--attest", "diff=the owner read the diff on 2026-12-15")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
			Expect(got.stdout).To(Equal("accepted S1, recording 2 results: suite, diff\n"))
			Expect(boardOf().Totals.Done).To(Equal(1))
		})

		// The whole of what `record` is for: a result is written when it
		// happens, against the tree it actually ran against, rather than
		// assembled at close time from runs whose output nobody still has.
		It("records a result and leaves the task in progress", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))

			got := invoke(args("record", "S1", "-f", suiteResult())...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
			Expect(got.stdout).To(Equal("recorded 1 result for S1: suite\n"))
			Expect(boardOf().Totals.InProgress).To(Equal(1), "record stops where close accepts")

			shown := invoke(args("show", "S1")...)
			Expect(shown.stdout).To(ContainSubstring("answered: true"))
		})

		// A result is recorded against work somebody is doing, which is the
		// question close asks first. The refusal is a gate's, so it is exit 1
		// and --force waives it.
		It("refuses a result for a task nobody has started, at the exit code a refusal has", func() {
			got := invoke(args("record", "S1", "-f", suiteResult())...)
			Expect(got.err).To(MatchError(task.ErrRefused))
			Expect(got.code).To(Equal(1))
			Expect(got.err.Error()).To(ContainSubstring("(unclaimed)"))

			forced := invoke(args("record", "S1", "-f", suiteResult(),
				"--force", "the run happened before the claim was given up")...)
			Expect(forced.code).To(Equal(0), "error: %v", forced.err)
			Expect(forced.stdout).To(ContainSubstring("recorded 1 override on S1 (unclaimed)"))
		})

		// close -f is shorthand for recording the rest and accepting in one
		// act, which is only true if the two read one file.
		It("accepts with the rest of the results, recorded or carried", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			Expect(invoke(args("record", "S1", "-f", suiteResult())...).code).To(Equal(0))

			got := invoke(args("close", "S1", "--attest", "diff=the owner read it")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(boardOf().Totals.Done).To(Equal(1))
		})

		// An acceptance records no reason of its own, as a start and a record
		// do not. What it says is the results, and prose about one goes against
		// the criterion it is about, which is what --attest is for; a sentence
		// filed loose beside them would be a second account of one judgment.
		It("records no reason beside the results, and takes no flag that would", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))

			got := invoke(args("close", "S1", "-f", suiteResult(),
				"--attest", "diff=the owner read it")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(lastEvent(repo, "S1").Reason).To(BeEmpty())

			Expect(invoke(args("close", "S1", "--note", "a note nobody chose")...).code).To(Equal(2))
			Expect(invoke(args("close", "S1", "--reason", "a reason the results carry")...).code).To(Equal(2))
		})

		It("accepts with nothing of its own when every answer is already in the log", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			Expect(invoke(args("record", "S1", "-f", suiteResult())...).code).To(Equal(0))
			Expect(invoke(args("record", "S1", "--attest", "diff=the owner read it")...).code).To(Equal(0))

			got := invoke(args("close", "S1")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("accepted S1\n"),
				"a line reporting 0 results would read as an acceptance that answered nothing")
			Expect(boardOf().Totals.Done).To(Equal(1))
		})

		It("records the same criterion twice, the later answer being the one the gate reads", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			monday := resultsFile("results:\n  - criterion: suite\n    data:\n      exit: 1\n")
			Expect(invoke(args("record", "S1", "-f", monday)...).code).To(Equal(0))

			got := invoke(args("record", "S1", "-f", suiteResult())...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(invoke(args("close", "S1", "--attest", "diff=read")...).code).To(Equal(0),
				"Wednesday's answer covers the criterion")
		})

		It("refuses a record that states no result at all", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			got := invoke(args("record", "S1")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("-f"))
		})

		It("refuses a results file naming a tree the repository does not hold", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			absent := resultsFile("results:\n  - criterion: suite\n    tree: " +
				strings.Repeat("0", 40) + "\n    data:\n      exit: 0\n")

			for _, verb := range [][]string{{"record", "S1"}, {"close", "S1"}} {
				got := invoke(args(append(verb, "-f", absent)...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.err.Error()).To(ContainSubstring("does not hold"))
				Expect(got.err).NotTo(MatchError(task.ErrRefused),
					"a file naming an object nobody has is the call being malformed, not the board saying no")
			}
		})

		It("reads a results file on standard input, as add and criteria do", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			got := invokeWithStdin("results:\n  - criterion: suite\n    data:\n      exit: 0\n",
				args("record", "S1", "-f", "-")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("recorded 1 result for S1: suite\n"))
		})

		It("refuses a results file that names the task the argument already named", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			got := invoke(args("record", "S1", "-f", resultsFile(
				"task: S1\nresults:\n  - criterion: suite\n    data:\n      exit: 0\n"))...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring(`"task"`))
		})

		DescribeTable("refuses a results file nothing could be read out of",
			func(body string, matches ...string) {
				Expect(invoke(args("start", "S1")...).code).To(Equal(0))
				got := invoke(args("record", "S1", "-f", resultsFile(body))...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				for _, match := range matches {
					Expect(got.err.Error()).To(ContainSubstring(match))
				}
			},
			Entry("a key no result is written with",
				"results:\n  - criterion: suite\n    treee: x\n    data:\n      exit: 0\n",
				"result 1 of", `"treee"`),
			Entry("a result naming no criterion",
				"results:\n  - data:\n      exit: 0\n", "names no criterion"),
			Entry("a result carrying no data",
				"results:\n  - criterion: suite\n", "may not say nothing"),
			Entry("a result whose data says nothing",
				"results:\n  - criterion: suite\n    data: {}\n", "may not say nothing"),
			Entry("an empty list", "results: []\n", "holds no result"),
			Entry("no list at all", "criterion: suite\n", `"criterion"`),
			Entry("data that is not a map",
				"results:\n  - criterion: suite\n    data: 7\n", "result 1 of", "does not read"),
		)

		It("refuses a close whose evidence leaves a criterion uncovered, by name", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))

			got := invoke(args("close", "S1", "--attest", "diff=the owner read the diff")...)
			Expect(got.err).To(MatchError(task.ErrRefused))
			Expect(got.code).To(Equal(1))
			Expect(got.err.Error()).To(ContainSubstring("uncovered:suite"))
		})

		It("exits 2 on an attestation that names no criterion or attests nothing", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			Expect(invoke(args("close", "S1", "--attest", "the owner read the diff")...).code).To(Equal(2))
			Expect(invoke(args("close", "S1", "--attest", "diff=")...).code).To(Equal(2))
		})

		It("refuses evidence that names a criterion the task does not declare", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			got := invoke(args("close", "S1", "--attest", "frobnicated=something")...)
			Expect(got.code).NotTo(Equal(0))
			Expect(got.err.Error()).To(ContainSubstring("does not declare"))
		})

		It("gives up a claim, which is the stop verb and not a force", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))

			got := invoke(args("stop", "S1", "--reason", "the agent died")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("S1 is back in the queue: the agent died\n"))
			Expect(invoke(args("start", "S1")...).code).To(Equal(0), "the task is startable again")
		})

		// Merged work is in no queue, and one whose acceptance was withdrawn is
		// not one nobody has got to yet: something was found wrong with it.
		It("says that merged work stays merged when it is given up, and who withdrew its acceptance", func() {
			did := func(verb ...string) string {
				GinkgoHelper()
				got := invoke(args(verb...)...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				return got.stdout
			}
			const (
				merged    = "\n  merged    and still to be accepted or reworked\n"
				withdrawn = "\n  accepted  withdrawn by \"the specs\": \"the code has to change\"\n"
			)
			Expect(did("start", "S1")).NotTo(Or(ContainSubstring(merged), ContainSubstring("withdrawn")))
			l, err := task.OpenLog(repo, task.BranchRef(task.DefaultBranch))
			Expect(err).NotTo(HaveOccurred())
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "S1", Kind: task.Shipped, Actor: task.SyncActor, Reason: "o/r#1 merged"})).To(Succeed())

			Expect(did("start", "S1")).To(And(ContainSubstring(merged), Not(ContainSubstring("withdrawn"))))
			Expect(did("stop", "S1", "--reason", "sam will")).To(Equal(
				"S1 is still merged, and waits to be accepted or reworked: sam will\n"))

			did("start", "S1")
			did("close", "S1", "--attest", "suite=read", "--attest", "diff=read")
			Expect(did("show", "S1", "--output", "text")).NotTo(ContainSubstring(merged))
			did("retract", "S1", "--reason", "the code has to change")
			Expect(did("stop", "S1", "--reason", "sam will")).To(Equal(
				"S1 is still merged, and waits to be accepted or reworked: sam will\n" +
					"its acceptance was withdrawn by the specs: \"the code has to change\"\n"))
			Expect(did("show", "S1", "--output", "text")).To(And(
				HavePrefix("S1  shipped\n"), ContainSubstring(merged), ContainSubstring(withdrawn)))
			Expect(did("start", "S1")).To(And(ContainSubstring(merged), ContainSubstring(withdrawn)))
		})

		It("withdraws a judgment and reports the dependents that had started", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			Expect(invoke(args("close", "S1",
				"-f", suiteResult(),
				"--attest", "diff=the owner read the diff")...).code).To(Equal(0))
			Expect(invoke(args("start", "S2")...).code).To(Equal(0))

			got := invoke(args("retract", "S1", "--reason", "the suite was green for the wrong reason")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("S1"))
			Expect(got.stdout).To(ContainSubstring("S2"), "the dependent that had started is reported")
		})

		// The withdrawal takes the answers with it: what is accepted next is
		// accepted on somebody having looked again, and until then every reading
		// says what the gate would.
		It("asks for every answer again once an acceptance is withdrawn", func() {
			did := func(verb ...string) string {
				GinkgoHelper()
				got := invoke(args(verb...)...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				return got.stdout
			}
			const outdated = ", unanswered: its last answer is from before the retraction]"
			did("start", "S1")
			did("record", "S1", "-f", suiteResult())
			did("close", "S1", "--attest", "diff=read")
			did("retract", "S1", "--reason", "it was another branch")

			got := invoke(args("close", "S1")...)
			Expect(got.err).To(MatchError(task.ErrRefused))
			Expect(got.code).To(Equal(1))
			Expect(got.err).To(MatchError(And(ContainSubstring("(uncovered:suite)"), ContainSubstring("(uncovered:diff)"))))

			Expect(did("show", "S1")).To(And(
				ContainSubstring("answered: false"), Not(ContainSubstring("answered: true")), Not(ContainSubstring("tree:"))))
			Expect(did("show", "S1", "--output", "text")).To(And(
				ContainSubstring("[command"+outdated), ContainSubstring("[judgment"+outdated),
				ContainSubstring("since the retraction: the suite is green (uncovered:suite)")))
			Expect(did("history", "S1")).To(ContainSubstring("attest: read"), "the log keeps the answer")

			did("record", "S1", "-f", suiteResult())
			Expect(did("show", "S1", "--output", "text")).To(And(
				ContainSubstring("[command, answered against "), ContainSubstring("[judgment"+outdated)))
			Expect(invoke(args("close", "S1")...).err).To(MatchError(And(
				ContainSubstring("(uncovered:diff)"), Not(ContainSubstring("uncovered:suite")))))
			Expect(did("close", "S1", "--attest", "diff=read on the right branch")).To(Equal("accepted S1, recording 1 result: diff\n"))
			Expect(did("show", "S1")).NotTo(ContainSubstring("answered: false"))
		})

		// The one thing a reading of the log cannot recover, said at the one
		// moment it is available. `show` cannot report how a criterion was
		// settled and does not try: the evidence is in `data`, which is
		// free-form and uninterpreted, so reading `attest` out of one would
		// invent a distinction the tool cannot make. What these two verbs know
		// is that the answer arrived through THE FLAG, which is a fact about
		// the invocation and privileges no key.
		Describe("attesting a criterion a command could have settled", func() {
			// S1's `suite` names a command and its `diff` names none, so one
			// fixture carries both halves of this.
			const attestation = "suite=read the last run by hand; the runner is down"

			// logged is how many events the log holds, which is what says the
			// warning wrote nothing to it.
			logged := func() int {
				GinkgoHelper()
				l, err := task.OpenLog(repo, task.BranchRef(task.DefaultBranch))
				Expect(err).NotTo(HaveOccurred())
				all, err := l.Read()
				Expect(err).NotTo(HaveOccurred())
				return len(all)
			}

			BeforeEach(func() {
				Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			})

			It("warns, naming the criterion and what the record will and will not show", func() {
				got := invoke(args("record", "S1", "--attest", attestation)...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.stderr).To(ContainSubstring(
					"--attest answered 1 criterion a command could have settled"))
				Expect(got.stderr).To(ContainSubstring(`suite  $ "make check"`),
					"it names the criterion, and the command that could have settled it")
				Expect(got.stderr).To(ContainSubstring("the record will show each answered"))
				Expect(got.stderr).To(ContainSubstring("it will not show that nothing ran"))
				Expect(got.stderr).To(ContainSubstring("history S1"),
					"and it names the verb that prints the evidence")
			})

			It("says nothing for a criterion nothing but somebody's judgment could settle", func() {
				got := invoke(args("record", "S1", "--attest", "diff=the owner read the diff")...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.stderr).To(BeEmpty(),
					"an attestation IS the answer to a judgment criterion, and warning about it would be noise on every honest act")
			})

			It("leaves the exit code and the log exactly as they were", func() {
				before := logged()

				got := invoke(args("record", "S1", "--attest", attestation)...)
				Expect(got.code).To(Equal(0), "a warning is not a refusal: the write proceeds")
				Expect(logged()).To(Equal(before+1), "one event, as a record with no warning writes")

				wrote := lastEvent(repo, "S1")
				Expect(wrote.Results).To(HaveLen(1))
				Expect(wrote.Results[0].Criterion).To(Equal("suite"))
				Expect(wrote.Results[0].Data).To(Equal(map[string]any{
					"attest": "read the last run by hand; the runner is down",
				}), "nothing the warning says is written down: it would become a key in data, which is the thing the design un-privileged")

				read := invoke(args("history", "S1", "--output", "yaml")...)
				Expect(read.err).NotTo(HaveOccurred(), "stderr: %s", read.stderr)
				Expect(read.stdout).NotTo(ContainSubstring("warning"))
			})

			It("writes it to stderr, where a reader looking for output will not read it as any", func() {
				got := invoke(args("record", "S1", "--attest", attestation)...)
				Expect(got.stdout).To(Equal("recorded 1 result for S1: suite\n"),
					"stdout carries the verb's answer and nothing else")
				Expect(got.stderr).NotTo(BeEmpty())

				accepted := invoke(args("close", "S1", "--attest", "diff=the owner read the diff")...)
				Expect(accepted.stdout).To(Equal("accepted S1, recording 1 result: diff\n"))
				Expect(boardOf().Totals.Done).To(Equal(1), "and the board a caller parses still parses")
			})

			It("says the same thing on record as on close", func() {
				recorded := invoke(args("record", "S1", "--attest", attestation)...)
				Expect(recorded.stderr).NotTo(BeEmpty())

				accepted := invoke(args("close", "S1",
					"--attest", attestation,
					"--attest", "diff=the owner read the diff")...)
				Expect(accepted.code).To(Equal(0), "error: %v", accepted.err)
				Expect(accepted.stderr).To(Equal(recorded.stderr),
					"one fact about one flag, and what the verb then does with the answer is not what the warning is about")
			})

			It("says nothing for a result stated in a file, which the flag is not", func() {
				fromRun := invoke(args("record", "S1", "-f", suiteResult())...)
				Expect(fromRun.err).NotTo(HaveOccurred(), "stderr: %s", fromRun.stderr)
				Expect(fromRun.stderr).To(BeEmpty(),
					"a file naming the tree a run happened against is the act the design asks for, and a warning on it would fire on every honest answer")

				// The same file with an attestation in it, which is what the
				// tool must NOT read: `attest` is a key in a map the design
				// declares free-form and uninterpreted, and keying on it here
				// would privilege exactly what `show` was forbidden to read.
				byHand := invoke(args("record", "S1", "-f", resultsFile(
					"results:\n  - criterion: suite\n    data:\n      attest: read it by hand\n"))...)
				Expect(byHand.err).NotTo(HaveOccurred(), "stderr: %s", byHand.stderr)
				Expect(byHand.stderr).To(BeEmpty())
			})
		})
	})

	Describe("remove and restore", func() {
		It("takes a task off the board and puts it back, recording who and why each time", func() {
			got := invoke(args("remove", "s2", "--reason", "S3 does it")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("removed S2 from the board: S3 does it\n"))
			Expect(lastEvent(repo, "S2")).To(And(
				HaveField("Kind", task.Removed), HaveField("Actor", "the specs"), HaveField("Reason", "S3 does it")))

			got = invoke(args("restore", "s2", "--reason", "S3 does not")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("restored S2 to the board: S3 does not\n"))
			Expect(lastEvent(repo, "S2")).To(And(
				HaveField("Kind", task.Restored), HaveField("Actor", "the specs"), HaveField("Reason", "S3 does not")))
			Expect(boardOf().Totals).To(And(HaveField("Blocked", 1), HaveField("Removed", 0)))
		})

		It("exits 1 where the board holds the task up, saying what does and what gets past it", func() {
			held := invoke(args("remove", "S1", "--reason", "r")...)
			Expect(held.code).To(Equal(1), "error: %v", held.err)
			Expect(held.err).To(MatchError(ContainSubstring("while these depend on it: S2; undepend drops the edge")))

			live := invoke(args("restore", "S1", "--reason", "r")...)
			Expect(live.code).To(Equal(1), "error: %v", live.err)
			Expect(live.err).To(MatchError(ContainSubstring("was not removed")))

			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			begun := invoke(args("remove", "S1", "--reason", "r")...)
			Expect(begun.code).To(Equal(1), "error: %v", begun.err)
			Expect(begun.err).To(MatchError(ContainSubstring("held by the specs")))
		})

		// The brief is what somebody handed the id reads first, so it says who
		// to ask before it says that nothing may be started.
		It("is said in the brief, with who did it and why, and gone from it after a restore", func() {
			Expect(invoke(args("remove", "S2", "--reason", "S3 does it")...).code).To(Equal(0))
			got := invoke(args("show", "S2", "--output", "text")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(HavePrefix("S2  removed\n"))
			Expect(got.stdout).To(ContainSubstring("\n  removed   by \"the specs\": \"S3 does it\"\n"))
			Expect(got.stdout).To(ContainSubstring(
				"so there is nothing to start (removed)\n    no --force waives it: the way past is restore"))

			Expect(invoke(args("restore", "S2", "--reason", "r")...).code).To(Equal(0))
			Expect(invoke(args("show", "S2", "--output", "text")...).stdout).NotTo(ContainSubstring("removed"))
		})

		It("leaves the verbs that say what a task is working on it, and the ones that name it refused", func() {
			Expect(invoke(args("remove", "S2", "--reason", "S3 does it")...).code).To(Equal(0))
			Expect(invoke(args("add", "S3", "the one that does")...).code).To(Equal(0))
			for _, call := range [][]string{
				{"tag", "S2", "area=docs"},
				{"untag", "S2", "area"},
				{"criteria", "S2", "--name", "extra", "--text", "one more"},
				{"undepend", "S2", "--on", "S1"},
				{"depend", "S2", "--on", "S1"},
			} {
				got := invoke(args(call...)...)
				Expect(got.code).To(Equal(0), "%v: %v", call, got.err)
			}
			for _, call := range [][]string{
				{"depend", "S3", "--on", "S2"},
				{"add", "S2", "a second one"},
			} {
				got := invoke(args(call...)...)
				Expect(got.code).To(Equal(2), "%v: %v", call, got.err)
				Expect(got.err).To(MatchError(ContainSubstring("restore is what puts it back on the board")), "%v", call)
			}
		})
	})

	Describe("--force", func() {
		BeforeEach(func() {
			Expect(invoke(args("add", "S0", "no criteria")...).code).To(Equal(0))
		})

		It("waives what the verb refuses, records each refusal, and reports both", func() {
			got := invoke(args("start", "S0", "--force", "the criteria are being written")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring(
				"recorded 1 override on S0 (incomplete): the criteria are being written"))
			Expect(got.stdout).To(ContainSubstring("started S0"))

			view := boardOf()
			Expect(view.Totals.Forced).To(Equal(1))
			Expect(view.Totals.InProgress).To(Equal(1))
		})

		// Every verb a gate stands in front of declares it AND reads it, which
		// a refusal naming the flag is what proves: a flag declared and never
		// read would be accepted and ignored.
		DescribeTable("is on every verb a gate stands in front of",
			func(verb string, rest ...string) {
				got := invoke(args(append([]string{verb}, rest...)...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.err.Error()).To(ContainSubstring("--force records why"))
			},
			Entry("start", "start", "S0", "--force", "  "),
			Entry("close", "close", "S1", "--force", "  "),
			Entry("record", "record", "S0", "--attest", "a=b", "--force", "  "),
			Entry("depend", "depend", "S1", "--on", "S0", "--force", "  "),
		)

		DescribeTable("is on no verb a gate does not stand in front of",
			func(verb string, rest ...string) {
				got := invoke(args(append([]string{verb}, rest...)...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.err.Error()).To(ContainSubstring("unknown flag"))
			},
			Entry("add", "add", "S9", "a title", "--force", "why"),
			Entry("stop", "stop", "S1", "--reason", "r", "--force", "why"),
			Entry("retract", "retract", "S1", "--force", "why"),
			Entry("remove", "remove", "S2", "--reason", "r", "--force", "why"),
			Entry("restore", "restore", "S2", "--reason", "r", "--force", "why"),
			Entry("undepend", "undepend", "S1", "--on", "S0", "--force", "why"),
			Entry("criteria", "criteria", "S0", "--name", "c", "--text", "t", "--force", "why"),
		)

		It("replaced the force verb, which this binary no longer has", func() {
			got := invoke(args("force", "S0", "--reason", "r", "--overrides", "incomplete")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring(`unknown command "force"`))
		})

		DescribeTable("is a usage error where there is nothing for it to waive",
			func(rest ...string) {
				got := invoke(args(rest...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.err).NotTo(MatchError(task.ErrRefused),
					"a flag nobody needed must not read as a refusal")
			},
			Entry("a value pflag has nothing to read", "start", "S0", "--force"),
			Entry("a start the gate holds nothing against", "start", "S1",
				"--force", "nothing is refused"),
			Entry("an edge onto work nobody has begun", "depend", "S1", "--on", "S0",
				"--force", "nothing is refused"),
		)

		// THE DEFECT: this succeeded, exit 0, having first printed the two
		// refusals it waived. The board then carried a row for a task nobody
		// added -- claimed, counted in the totals, no title -- and the `add`
		// below folded it to a draft without clearing `!forced`, so a task that
		// was only ever a typo wore the mark for the life of the board (owner,
		// 2026-12-21).
		It("refuses a start of a task the board does not hold, and leaves the board as it was", func() {
			before := boardOf()
			got := invoke(args("start", "E-9", "--force", "it exists somewhere else")...)
			Expect(got.code).To(Equal(1), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("(unadded)"))
			Expect(got.err.Error()).To(ContainSubstring(
				"no --force waives it: the way past is add, which is the one act that makes a task exist"))
			Expect(boardOf()).To(Equal(before), "the board moved under a refusal")

			// And the way past leaves a task with nothing on it, where the
			// forced start left one wearing a mark nothing ever cleared.
			Expect(invoke(args("add", "E-9", "a title typed later")...).code).To(Equal(0))
			added := boardOf()
			Expect(added.Totals.Forced).To(BeZero())
			Expect(added.Tasks).To(ContainElement(HaveField("ID", "E-9")))
			for _, row := range added.Tasks {
				if row.ID == "E-9" {
					Expect(row.Forced).To(BeFalse())
					Expect(row.ForcedOver).To(BeEmpty())
					Expect(row.State).To(Equal(task.StatusDraft))
				}
			}
		})

		DescribeTable("refuses an act on a task already accepted, and leaves the log as it was",
			func(rest ...string) {
				Expect(invoke(args("close", "S1", "--force", "first")...).code).To(Equal(0))
				before := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))

				got := invoke(args(rest...)...)
				Expect(got.code).To(Equal(1), "stdout: %s, error: %v", got.stdout, got.err)
				Expect(got.stdout).To(BeEmpty())
				Expect(got.err).To(MatchError(ContainSubstring("S1 is already accepted")))
				Expect(got.err).To(MatchError(ContainSubstring("retract")))
				Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before))
			},
			Entry("close", "close", "S1"),
			Entry("close --force", "close", "S1", "--force", "second"),
			Entry("start", "start", "S1"),
			Entry("start --force", "start", "S1", "--force", "second"),
			Entry("record", "record", "S1", "--attest", "diff=read again"),
			Entry("record --force", "record", "S1", "--attest", "diff=read again", "--force", "second"),
		)

		// A reader is told to copy the name in the parentheses onto a --force,
		// so the one name that is not to be copied says so on the line that
		// offers it rather than only when the force is refused (cli/brief.go,
		// writeRefusals).
		It("says so on the gate's own line, where the name is read", func() {
			got := invoke(args("show", "E-9", "--output", "text")...)
			Expect(got.code).To(Equal(0), "error: %v", got.err)
			Expect(got.stdout).To(ContainSubstring(
				"so there is nothing to start (unadded)\n" +
					"    no --force waives it: the way past is add"))
		})

		// The brief said one thing and the close did another: a task with no
		// criteria reached `done` in two commands, its own brief having printed
		// the acceptance gate refusing `incomplete`. A reader had nothing in
		// front of them saying which of the two lists the close would act on, so
		// this asserts the marker as well as the refusal (owner, 2026-12-21).
		It("does not let a forced start accept a task nothing defines acceptance for", func() {
			got := invoke(args("start", "S0", "--force", "the criteria are being written")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("incomplete  asked again at every gate"))
			Expect(got.stdout).To(ContainSubstring(
				"so there is nothing for the evidence to answer (incomplete)"))

			accepted := invoke(args("close", "S0")...)
			Expect(accepted.err).To(MatchError(task.ErrRefused))
			Expect(accepted.code).To(Equal(1))
			Expect(accepted.err.Error()).To(ContainSubstring("(incomplete)"))
			Expect(boardOf().Totals.Done).To(BeZero(), "a task with no criteria reached done")
		})

		It("says of a criterion waived that a close is what asks again", func() {
			Expect(invoke(args("start", "S1")...).err).NotTo(HaveOccurred())
			Expect(invoke(args("close", "S1", "--force", "the suite is gone")...).err).NotTo(HaveOccurred())
			Expect(invoke(args("show", "S1", "--output", "text")...).stdout).To(MatchRegexp(`(?m)^  uncovered:suite +asked again at every close$`))
		})

		It("does not let a forced record accept the work as well", func() {
			forced := invoke(args("record", "S1", "--attest", "suite=ran by hand",
				"--force", "the run happened before the claim was given up")...)
			Expect(forced.code).To(Equal(0), "error: %v", forced.err)

			accepted := invoke(args("close", "S1", "--attest", "diff=the owner read it")...)
			Expect(accepted.err).To(MatchError(task.ErrRefused))
			Expect(accepted.err.Error()).To(ContainSubstring("(unclaimed)"))
		})

		// Only a dependency's override reaches a later act, and the brief says
		// which of the two a row is: what was settled is that the work goes ahead
		// without it, so a gate re-asking it would be the tool forgetting a
		// decision. Under the old names the close re-raised it, as
		// `close:blocked:S0` against a forced `start:blocked:S0`.
		It("waives the fact, so the acceptance finds a forced dependency covered", func() {
			Expect(invoke(args("depend", "S1", "--on", "S0")...).code).To(Equal(0))

			got := invoke(args("start", "S1", "--force", "S0 is not landing this week")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("(blocked:S0)"))
			Expect(got.stdout).To(ContainSubstring("blocked:S0  carries to every gate that asks"))

			accepted := invoke(args("close", "S1",
				"--attest", "suite=ran by hand", "--attest", "diff=the owner read it")...)
			Expect(accepted.code).To(Equal(0),
				"the acceptance gate re-raised a waived dependency: %v", accepted.err)
		})

		// Read off the command and never from the environment: a variable that
		// waived every gate in front of every later command, with nothing on
		// any command line saying so, is the hatch becoming the route.
		It("is not read from the environment, unlike every other flag", func() {
			GinkgoT().Setenv("PITMASTER_FORCE", "the environment said so")
			got := invoke(args("start", "S0")...)
			Expect(got.err).To(MatchError(task.ErrRefused))
			Expect(got.code).To(Equal(1))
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
			hand := handCommitOnLog()

			got := invoke(args("status", "--detail")...)
			Expect(got.err).To(MatchError(task.ErrForeignCommit))
			Expect(got.code).To(Equal(3), "error: %v", got.err)
			Expect(got.stdout).To(ContainSubstring("S1"),
				"a board nobody can read is the worse answer for the one person who has to repair this")
			// Returned, not printed by the verb: main prints what Run returns,
			// so a verb that printed it as well put the whole refusal on the
			// screen twice.
			Expect(got.stderr).To(BeEmpty())
			Expect(got.err.Error()).To(ContainSubstring(hand), "the commit to undo is named")
			Expect(got.err.Error()).To(ContainSubstring("--force does not cover this"))
		})

		// A graph's whole content is its edges, and an event that would not
		// decode can leave a node drawn and false -- waiting on nothing, or
		// startable -- with nothing in a picture to say so.
		It("refuses a graph outright, where status renders what it could read", func() {
			handCommitOnLog()

			got := invoke(args("graph")...)
			Expect(got.err).To(MatchError(task.ErrForeignCommit))
			Expect(got.code).To(Equal(3), "error: %v", got.err)
			Expect(got.stdout).To(BeEmpty(), "half a graph is a picture that says nothing is missing")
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

			got := invoke(args("start", "S0", "--force", "the criteria are being written")...)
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

			got := invoke(args("push")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			local := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))
			Expect(got.stdout).To(ContainSubstring(local))
			Expect(git(remote, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(local))
		})
	})

	Describe("pull", func() {
		// The clone is the case: a fresh one holds the log as a remote ref
		// that no verb reads, so status there is exit 3 until pull has run.
		It("takes the published board into a clone, which then reads it", func() {
			parent := GinkgoT().TempDir()
			git(parent, "init", "-q", "--bare", "remote.git")
			remote := filepath.Join(parent, "remote.git")
			git(repo, "remote", "add", "origin", remote)
			Expect(invoke(args("push")...).code).To(Equal(0))

			clone := filepath.Join(GinkgoT().TempDir(), "clone")
			git(parent, "clone", "-q", remote, clone)
			there := []string{"--repo", clone, "--actor", "the specs", "--log-level", "error"}

			Expect(invoke(append(append([]string{}, there...), "status")...).code).To(Equal(3),
				"a clone has no board until the log branch is taken")

			got := invoke(append(append([]string{}, there...), "pull")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))))

			after := invoke(append(append([]string{}, there...), "status", "--detail")...)
			Expect(after.code).To(Equal(0))
			Expect(after.stdout).To(ContainSubstring("S1"))
		})

		It("writes nothing and says so when the remote holds what this copy holds", func() {
			parent := GinkgoT().TempDir()
			git(parent, "init", "-q", "--bare", "remote.git")
			git(repo, "remote", "add", "origin", filepath.Join(parent, "remote.git"))
			Expect(invoke(args("push")...).code).To(Equal(0))
			held := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))

			got := invoke(args("pull")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("already"))
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(held))
		})

		It("reports a remote that has published no log as pitmaster could not carry it out", func() {
			parent := GinkgoT().TempDir()
			git(parent, "init", "-q", "--bare", "remote.git")
			git(repo, "remote", "add", "origin", filepath.Join(parent, "remote.git"))

			got := invoke(args("pull")...)
			Expect(got.code).To(Equal(3), "a log that is not there is not a refusal and not a usage error")
			Expect(got.err).To(MatchError(ContainSubstring("pitmaster push")))
		})
	})

	Describe("history", func() {
		// The account the fold drops: who did what, in order, with the
		// evidence. Monday's failing answer is in it and Wednesday's is the
		// one show reports.
		It("prints every event about one task, with the data show leaves out", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			Expect(invoke(args("record", "S1", "--attest", "suite=ran it by hand")...).code).To(Equal(0))

			got := invoke(args("history", "S1")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(HavePrefix("S1  3 events"))
			Expect(got.stdout).To(ContainSubstring("added"))
			Expect(got.stdout).To(ContainSubstring("started"))
			Expect(got.stdout).To(ContainSubstring("recorded"))
			Expect(got.stdout).To(ContainSubstring("ran it by hand"), "the evidence itself")

			shown := invoke(args("show", "S1")...)
			Expect(shown.stdout).NotTo(ContainSubstring("ran it by hand"))
		})

		It("reports the board's events when no task is named", func() {
			got := invoke(args("history")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(HavePrefix("the board  2 events"))
			Expect(got.stdout).To(ContainSubstring("S1"))
			Expect(got.stdout).To(ContainSubstring("S2"))
		})

		It("emits the same account for a caller", func() {
			got := invoke(args("history", "S1", "--output", "yaml")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			var c struct {
				Task   string `yaml:"task"`
				Events []struct {
					Kind  string `yaml:"kind"`
					Actor string `yaml:"actor"`
					Event string `yaml:"event"`
				} `yaml:"events"`
			}
			Expect(yaml.Unmarshal([]byte(got.stdout), &c)).To(Succeed())
			Expect(c.Task).To(Equal("S1"))
			Expect(c.Events).To(HaveLen(1))
			Expect(c.Events[0].Kind).To(Equal("added"))
			Expect(c.Events[0].Event).NotTo(BeEmpty(), "each entry names the commit that appended it")
		})

		It("writes nothing, as every read-only verb does", func() {
			before := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))
			Expect(invoke(args("history")...).code).To(Equal(0))
			Expect(invoke(args("history", "S1")...).code).To(Equal(0))
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before))
		})

		It("reports an id the log holds nothing about as nothing, not as an error", func() {
			got := invoke(args("history", "nosuch")...)
			Expect(got.code).To(Equal(0))
			Expect(got.stdout).To(HavePrefix("nosuch  0 events"))
		})

		It("refuses a rendering this binary does not have", func() {
			Expect(invoke(args("history", "S1", "--output", "csv")...).code).To(Equal(2))
		})
	})
})
