package cli_test

import (
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

var _ = Describe("prioritize and next", func() {
	var repo string

	// Four tasks somebody can read the order of: urgent waits for base, and side
	// changes the same code as base.
	const four = `tasks:
  - {id: side, title: the side road, priority: 20, conflicts: [base], tags: {unit: b}, criteria: [{name: c, text: done}]}
  - {id: base, title: the base, tags: {unit: a}, criteria: [{name: c, text: done}]}
  - {id: urgent, title: what is wanted, dependencies: [base], priority: 90, tags: {unit: a}, criteria: [{name: c, text: done}]}
  - {id: later, title: some day, priority: -5, tags: {unit: b}, criteria: [{name: c, text: done}]}
`

	run := func(rest ...string) result {
		return invoke(append([]string{"--repo", repo, "--actor", "dana", "--log-level", "error"}, rest...)...)
	}
	ok := func(rest ...string) string {
		GinkgoHelper()
		got := run(rest...)
		Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
		return got.stdout
	}
	file := func(body string) string {
		GinkgoHelper()
		path := filepath.Join(GinkgoT().TempDir(), "tasks.yaml")
		Expect(os.WriteFile(path, []byte(body), 0o600)).To(Succeed())
		return path
	}
	tip := func() string { return git(repo, "rev-parse", task.BranchRef(task.DefaultBranch)) }

	BeforeEach(func() { repo = emptyRepo() })

	Describe("prioritize", func() {
		BeforeEach(func() { ok("add", "T-1", "a task", "--priority", "10", "--reason", "the plan") })

		It("records what add states, as its own event", func() {
			e := lastEvent(repo, "T-1")
			Expect(e.Kind).To(Equal(task.Prioritized))
			Expect(e.Priority).To(Equal(int64(10)))
			Expect(e.Reason).To(Equal("the plan"))

			ok("add", "T-2", "one nobody gave a priority")
			Expect(lastEvent(repo, "T-2").Kind).To(Equal(task.Added))
		})

		It("is recorded with the actor and the reason, and echoes the task as the board spells it", func() {
			Expect(ok("prioritize", "t-1", "--to", "-3", "--reason", "it can wait")).To(Equal("set the priority of T-1 to -3\n"))
			e := lastEvent(repo, "T-1")
			Expect(e.Priority).To(Equal(int64(-3)))
			Expect(e.Actor).To(Equal("dana"))
			Expect(e.Reason).To(Equal("it can wait"))
		})

		It("shows wherever the task's definition does", func() {
			Expect(ok("show", "T-1")).To(ContainSubstring("priority: 10\n"))
			Expect(ok("show", "T-1", "--spec")).To(ContainSubstring("priority: 10\n"))
			Expect(ok("show", "T-1", "--output", "text")).To(ContainSubstring("\n  priority  10\n"))
			Expect(ok("status", "--output", "yaml")).To(ContainSubstring("\n    priority: 10\n"))

			ok("prioritize", "T-1", "--to", "0")
			Expect(ok("history", "T-1")).To(MatchRegexp(`prioritized  dana  to 10  "the plan"\n +prioritized  dana  to 0\n`))
			Expect(ok("history", "T-1", "--output", "yaml")).To(ContainSubstring("priority: 0\n"))
			for _, args := range [][]string{{"show", "T-1"}, {"show", "T-1", "--spec"}, {"show", "T-1", "--output", "text"}, {"status", "--output", "yaml"}} {
				Expect(ok(args...)).NotTo(ContainSubstring("priority"), "0 is what a task nobody gave one has")
			}
		})

		It("reads back what show --spec wrote", func() {
			spec := ok("show", "T-1", "--spec")
			repo = emptyRepo()
			ok("add", "-f", file(spec))
			Expect(ok("show", "T-1", "--spec")).To(Equal(spec))
		})

		DescribeTable("refuses a call that is malformed, and writes nothing",
			func(match string, rest ...string) {
				before := tip()
				got := run(rest...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.err).To(MatchError(ContainSubstring(match)))
				Expect(tip()).To(Equal(before))
			},
			Entry("no priority", "--to is required", "prioritize", "T-1"),
			Entry("an empty one", "not a whole number", "prioritize", "T-1", "--to", ""),
			Entry("a word", `"high" is not a whole number`, "prioritize", "T-1", "--to", "high"),
			Entry("one that does not fit", "not a whole number from", "prioritize", "T-1", "--to", "9223372036854775808"),
			Entry("a fraction, as add reads it", "not a whole number", "add", "T-2", "t", "--priority", "1.5"),
			Entry("a task the board does not hold", "T-9", "prioritize", "T-9", "--to", "1"),
			Entry("one beside a file, which states its own", "--priority would be ignored", "add", "-f", "x.yaml", "--priority", "1"),
		)

		// The decoder takes most of these for a number nobody wrote.
		DescribeTable("refuses one a file states that is not a whole number",
			func(value string) {
				got := run("add", "-f", file("tasks:\n  - {id: T-2, title: t}\n  - {id: T-3, title: t, priority: "+value+"}\n"))
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.err).To(MatchError(And(ContainSubstring("task 2 of"), ContainSubstring("whole number"))))
			},
			Entry("a fraction", "1.5"),
			Entry("a whole number with a fraction's point", "2.0"),
			Entry("nothing", ""),
			Entry("a word", "high"),
			Entry("a number in quotes", `"5"`),
			Entry("one that does not fit", "9223372036854775808"),
			Entry("a list", "[5]"),
		)

		It("reads the same digits as the same number on a command line and in a file", func() {
			ok("add", "-f", file("id: T-2\ntitle: t\npriority: 010\n"))
			Expect(lastEvent(repo, "T-2").Priority).To(Equal(int64(10)))
			ok("prioritize", "T-1", "--to", "010")
			Expect(lastEvent(repo, "T-1").Priority).To(Equal(int64(10)))
		})

		It("takes none from the environment, which every add would then carry", func() {
			GinkgoT().Setenv("PITMASTER_PRIORITY", "7")
			ok("add", "T-2", "t")
			Expect(lastEvent(repo, "T-2").Kind).To(Equal(task.Added))
		})
	})

	Describe("next", func() {
		BeforeEach(func() { ok("add", "-f", file(four)) })

		It("lists what to start, writes nothing and asks for no actor", func() {
			GinkgoT().Setenv("PITMASTER_ACTOR", "")
			before := tip()
			got := invoke("--repo", repo, "next")
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(HavePrefix(
				"base   90  the base  for urgent, its own is 0\n" +
					"later  -5  some day\n" +
					"\nleft out, each conflicting with a task that goes first\n" +
					"  side  20  the side road  conflicts with base\n" +
					"\norigin  "))
			Expect(tip()).To(Equal(before))
		})

		It("names a first line start takes, until nothing is left to start", func() {
			var started []string
			for range 5 {
				id := strings.Fields(ok("next", "--limit", "1"))[0]
				if id == "nothing" {
					break
				}
				ok("start", id)
				started = append(started, id)
			}
			Expect(started).To(Equal([]string{"base", "later"}))
			Expect(ok("next")).To(HavePrefix("nothing to start\n\nnearest to a start\n" +
				"  base    in_progress  the base        dana\n" +
				"  urgent  blocked      what is wanted  waits on base\n" +
				"  side    blocked      the side road   conflicts with base\n" +
				"  later   in_progress  some day        dana\n"))
		})

		It("holds a task back for a more urgent one, which start does not, and the brief says so", func() {
			ok("add", "-f", file("{id: hot, title: the urgent one, priority: 95, conflicts: [base, later], criteria: [{name: c, text: done}]}\n"))
			ok("start", "base")
			Expect(ok("next")).To(HavePrefix("nothing to start\n" +
				"\nleft out, each conflicting with a task that goes first\n" +
				"  later  -5  some day  conflicts with hot\n"))
			Expect(ok("next", "--output", "yaml")).To(ContainSubstring("    conflicts_with:\n      - hot\n"))

			const why = "  hot: more urgent, with nothing but conflicts in the way\n"
			Expect(ok("show", "later", "--output", "text")).To(ContainSubstring("\nwould hold up" + why))
			Expect(ok("start", "later")).To(ContainSubstring("\nholds up" + why))
			Expect(ok("show", "side", "--output", "text")).NotTo(ContainSubstring("hold up"))
		})

		It("names merged work that a more urgent task waits for, and who withdrew its acceptance", func() {
			l, err := task.OpenLog(repo, task.BranchRef(task.DefaultBranch))
			Expect(err).NotTo(HaveOccurred())
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "base", Kind: task.Shipped, Actor: task.SyncActor, Reason: "o/r#1 merged"})).To(Succeed())
			const (
				heading = "\n\nmerged, to be taken up with start and accepted with close, or reworked where the acceptance was withdrawn\n"
				line    = "  base  90  the base  for urgent, its own is 0  waited for by urgent"
			)
			Expect(ok("next", "--limit", "1")).To(HavePrefix("side  20  the side road" + heading + line + "\n\norigin"))

			ok("start", "base")
			Expect(ok("next")).NotTo(ContainSubstring("to be accepted"))
			ok("close", "base", "--attest", "c=read")
			ok("retract", "base", "--reason", "it leaks")
			ok("stop", "base", "--reason", "sam will")
			Expect(ok("next")).To(ContainSubstring(line + "  acceptance withdrawn by dana: \"it leaks\"\n"))
			Expect(ok("next", "--output", "yaml")).To(ContainSubstring(`unaccepted:
  - id: base
    title: the base
    tags:
      unit: a
    priority: 0
    effective_priority: 90
    inherited_from: urgent
    waited_for_by:
      - urgent
    acceptance_withdrawn:
      actor: dana
      reason: it leaks
`))
		})

		It("is one document for a program", func() {
			got := ok("next", "--output", "yaml")
			Expect(got).To(HavePrefix(`tasks:
  - id: base
    title: the base
    tags:
      unit: a
    priority: 0
    effective_priority: 90
    inherited_from: urgent
  - id: later
`))
			Expect(got).To(ContainSubstring("left_out:\n  - id: side\n"))
			Expect(got).To(ContainSubstring("    conflicts_with:\n      - base\n"))
			Expect(got).To(ContainSubstring("\nfreshness:\n"))
			Expect(got).NotTo(ContainSubstring("held:"))
		})

		It("exits 0 on an empty list, which the document still states", func() {
			Expect(ok("next", "--output", "yaml", "--tag", "unit=nosuch")).To(HavePrefix("tasks: []\n"))
			Expect(ok("next", "--tag", "unit=nosuch")).To(HavePrefix("nothing to start: no unfinished task carries unit=\"nosuch\"\n"))
		})

		It("narrows the list to a tag and still judges the whole board", func() {
			Expect(ok("next", "--tag", "unit=b")).To(HavePrefix("later  -5  some day\n\nleft out"))
		})

		It("refuses a limit that lists nothing, and takes none from the environment", func() {
			for _, limit := range []string{"0", "-1", "many"} {
				Expect(run("next", "--limit", limit).code).To(Equal(2), limit)
			}
			GinkgoT().Setenv("PITMASTER_LIMIT", "1")
			Expect(ok("next")).To(ContainSubstring("\nlater "))
		})

		It("lists nothing from a log that is not whole, since what it lists is acted on", func() {
			git(repo, "update-ref", task.BranchRef(task.DefaultBranch),
				git(repo, "commit-tree", tip()+"^{tree}", "-p", tip(), "-m", "by hand"))
			got := run("next")
			Expect(got.code).To(Equal(3), "error: %v", got.err)
			Expect(got.stdout).To(BeEmpty())
		})
	})
})
