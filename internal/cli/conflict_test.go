package cli_test

import (
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// The fixture is verbs_test.go's with two tasks beside it that change the same
// code and wait on nothing.
var _ = Describe("the verbs that declare and drop a conflict", func() {
	var repo string

	BeforeEach(func() {
		repo = trackedRepo()
		for _, id := range []string{"V-27", "V-28"} {
			got := invoke("--repo", repo, "--actor", "dana", "add", "-f", taskFile(id, "title: "+id+"\n"))
			Expect(got.err).NotTo(HaveOccurred())
		}
	})

	run := func(rest ...string) result {
		return invoke(append([]string{"--repo", repo, "--actor", "dana", "--log-level", "error"}, rest...)...)
	}
	ok := func(rest ...string) string {
		GinkgoHelper()
		got := run(rest...)
		Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
		return got.stdout
	}

	It("are recorded with the actor and the reason, and echo both tasks as the board spells them", func() {
		Expect(ok("conflict", "v-27", "--with", "v-28", "--reason", "both rewrite schedule.go")).
			To(Equal("V-27 now conflicts with V-28\n"))
		e := lastEvent(repo, "V-27")
		Expect(e.Kind).To(Equal(task.Conflicted))
		Expect(e.Conflicts).To(Equal([]string{"v-28"}))
		Expect(e.Actor).To(Equal("dana"))
		Expect(e.Reason).To(Equal("both rewrite schedule.go"))

		Expect(ok("unconflict", "V-28", "--with", "V-27", "--reason", "it was split")).
			To(Equal("V-28 no longer conflicts with V-27\n"))
		e = lastEvent(repo, "V-28")
		Expect(e.Kind).To(Equal(task.Unconflicted))
		Expect(e.Reason).To(Equal("it was split"))
	})

	It("name every task --with does, in one act", func() {
		Expect(ok("conflict", "V-27", "--with", "V-28", "--with", "S1")).To(Equal("V-27 now conflicts with V-28, S1\n"))
		Expect(lastEvent(repo, "V-27").Conflicts).To(HaveLen(2))
	})

	It("refuse a call that names nobody, as a usage error", func() {
		for _, verb := range []string{"conflict", "unconflict"} {
			got := run(verb, "V-27")
			Expect(got.code).To(Equal(2))
			Expect(got.err).To(MatchError(ContainSubstring("--with names the task the conflict is with")))
		}
	})

	It("hold the other task, which start refuses and the board shows as blocked and by what", func() {
		ok("conflict", "V-27", "--with", "V-28")
		ok("start", "V-27")

		got := run("start", "V-28")
		Expect(got.code).To(Equal(1), "a gate's refusal")
		Expect(got.err).To(MatchError(ContainSubstring("(conflict:V-27)")))

		Expect(ok("status", "--detail")).To(MatchRegexp(`(?m)V-28 .*blocked.*conflicts with V-27`))
		Expect(ok("status", "--output", "yaml")).To(ContainSubstring("blocked_by_conflict:\n"))
		Expect(ok("show", "V-28")).To(ContainSubstring("blocked_by_conflict:\n  - V-27\n"))

		ok("stop", "V-27", "--reason", "V-28 goes first")
		Expect(ok("start", "V-28")).To(ContainSubstring("conflicts\n  V-27  blocked\n"), "and now V-28 holds it")
	})

	It("say in the brief which task a forced start runs beside", func() {
		ok("conflict", "V-27", "--with", "V-28")
		ok("start", "V-27")
		brief := ok("start", "V-28", "--force", "different halves of the file")
		Expect(brief).To(ContainSubstring("conflicts\n  V-27  in_progress\nin progress beside  V-27\n"))
		Expect(brief).NotTo(ContainSubstring("overrides that still stand"), "the one start it covered has landed")
		Expect(ok("show", "V-27")).To(ContainSubstring("in_progress_beside:\n  - V-28\n"))
		Expect(ok("status", "--output", "yaml")).To(ContainSubstring("in_progress_beside:\n"))
		Expect(ok("start", "S1")).NotTo(ContainSubstring("conflicts"), "a task with none has no such section")
	})

	It("refuse one between two tasks in progress, which --force records", func() {
		ok("start", "V-27")
		ok("start", "V-28")
		got := run("conflict", "V-27", "--with", "V-28")
		Expect(got.code).To(Equal(1))
		Expect(got.err).To(MatchError(ContainSubstring("(violated:V-28)")))
		Expect(ok("conflict", "V-27", "--with", "V-28", "--force", "found out late")).To(ContainSubstring("violated:V-28"))
	})

	It("have retract say what it leaves in progress together", func() {
		ok("conflict", "V-27", "--with", "V-28")
		ok("start", "V-27")
		ok("close", "V-27", "--attest", "c=it is done")
		ok("start", "V-28")
		Expect(ok("retract", "V-27", "--reason", "it was not")).To(ContainSubstring(
			"it is in progress again beside these, which it conflicts with:\n  V-28  in_progress  dana\n"))
	})

	Describe("add -f", func() {
		It("takes a conflict with a task listed later, and one stated on both once", func() {
			path := filepath.Join(GinkgoT().TempDir(), "tasks.yaml")
			Expect(os.WriteFile(path, []byte(`tasks:
  - {id: P-1, title: one, conflicts: [P-2, V-27]}
  - {id: P-2, title: two, conflicts: [P-1]}
`), 0o600)).To(Succeed())
			Expect(ok("add", "-f", path)).To(Equal("added 2 tasks: P-1, P-2\n"))
			Expect(ok("show", "P-2", "--spec")).To(ContainSubstring("conflicts:\n  - P-1\n"))
			Expect(ok("show", "V-27", "--spec")).To(ContainSubstring("conflicts:\n  - P-1\n"))
		})

		It("writes no task of a file whose conflict is refused", func() {
			got := run("add", "-f", taskFile("P-1", "title: one\nconflicts: [BC-99]\n"))
			Expect(got.code).To(Equal(2))
			Expect(got.err).To(MatchError(ContainSubstring("BC-99")))
			Expect(run("show", "P-1").stdout).NotTo(ContainSubstring("title"))
		})

		It("reads back what show --spec wrote for both, and states the same thing", func() {
			ok("conflict", "V-27", "--with", "V-28")
			specs := []string{ok("show", "V-27", "--spec"), ok("show", "V-28", "--spec")}

			another := emptyRepo()
			entries := make([]string, 0, len(specs))
			for _, spec := range specs {
				entries = append(entries, "  - "+strings.ReplaceAll(strings.TrimSpace(spec), "\n", "\n    "))
			}
			path := filepath.Join(GinkgoT().TempDir(), "both.yaml")
			Expect(os.WriteFile(path, []byte("tasks:\n"+strings.Join(entries, "\n")+"\n"), 0o600)).To(Succeed())
			got := invoke("--repo", another, "--actor", "dana", "add", "-f", path)
			Expect(got.err).NotTo(HaveOccurred())
			for i, id := range []string{"V-27", "V-28"} {
				Expect(invoke("--repo", another, "show", id, "--spec").stdout).To(Equal(specs[i]))
			}
		})
	})
})

// taskFile writes a file holding one task with one criterion, c, and whatever
// else body says about it.
func taskFile(id, body string) string {
	GinkgoHelper()
	path := filepath.Join(GinkgoT().TempDir(), "task.yaml")
	Expect(os.WriteFile(path, []byte("id: "+id+"\ncriteria: [{name: c, text: it is done}]\n"+body), 0o600)).To(Succeed())
	return path
}
