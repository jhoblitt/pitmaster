package cli_test

import (
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// The verbs that write what a task IS. The fixture is verbs_test.go's: a
// tracked repository whose log holds S1, which carries two criteria and waits
// on nothing, and S2, which waits on S1.
//
// Three properties the design states carry their own blocks below, because
// each of them is a silence somebody would otherwise discover much later: a
// list is validated whole and written whole, an unknown key is refused, and
// the content is recorded and never the path.
var _ = Describe("the verbs that write what a task is", func() {
	var (
		repo string
		at   []string
	)

	BeforeEach(func() {
		repo = trackedRepo()
		at = []string{"--repo", repo, "--actor", "the specs", "--log-level", "error"}
	})

	args := func(rest ...string) []string {
		return append(append([]string{}, at...), rest...)
	}

	// tip is the log's head. It is what says whether anything was written:
	// every append moves it, so a refusal that leaves it where it was wrote
	// nothing whatever.
	tip := func() string {
		GinkgoHelper()
		return git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))
	}

	// defOf is a task's definition as the log folds it, which is the only
	// place a definition lives.
	defOf := func(id string) task.Def {
		GinkgoHelper()
		l, err := task.OpenLog(repo, task.BranchRef(task.DefaultBranch))
		Expect(err).NotTo(HaveOccurred())
		d, err := task.FoldLog(l)
		Expect(err).NotTo(HaveOccurred())
		def, declared := d.Board().Def(id)
		Expect(declared).To(BeTrue(), "the board holds %s", id)
		return def
	}

	// file writes one -f input and hands back its path.
	file := func(name, body string) string {
		GinkgoHelper()
		path := filepath.Join(GinkgoT().TempDir(), name)
		Expect(os.WriteFile(path, []byte(body), 0o600)).To(Succeed())
		return path
	}

	// list is a file of three tasks whose third is whatever a spec puts there,
	// so that a defect on the last entry can be shown to leave the first two
	// unwritten.
	list := func(third string) string {
		return `tasks:
  - id: T-1
    title: the first
    criteria: [{name: done, text: it is done}]
  - id: T-2
    title: the second
    criteria: [{name: done, text: it is done}]
` + third
	}

	Describe("add -f", func() {
		It("reads one task, with every key a task is written with", func() {
			got := invoke(args("add", "-f", file("t-9.yaml", `id: T-9
title: the retired-shard check, made real or withdrawn
tags:
  unit: T
  area: tooling
dependencies: [S1]
criteria:
  - name: shard-sum
    text: the shard column sums all 32 shards
    command: go test ./internal/schedule -run TestShardSum
  - name: withdrawn
    text: if the check is withdrawn instead, README.md says so
`))...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("added T-9: the retired-shard check, made real or withdrawn\n"))

			def := defOf("t-9")
			Expect(def.ID).To(Equal("T-9"), "the defined spelling is what is echoed back")
			Expect(def.Tags).To(Equal(map[string]string{"unit": "T", "area": "tooling"}))
			Expect(def.DependsOn("S1")).To(BeTrue())
			Expect(def.Criteria).To(HaveLen(2))
			Expect(def.Criteria[0].Name).To(Equal("shard-sum"))
			Expect(def.Criteria[0].Command).To(Equal("go test ./internal/schedule -run TestShardSum"))
			Expect(def.Criteria[1].Command).To(BeEmpty(), "a command is optional")
		})

		It("reads a list under tasks:, where an entry may depend on an earlier one", func() {
			got := invoke(args("add", "-f", file("phase.yaml", list(`  - id: T-3
    title: the third
    dependencies: [T-1]
    criteria: [{name: done, text: it is done}]
`)))...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("added 3 tasks: T-1, T-2, T-3\n"))
			Expect(defOf("T-3").DependsOn("T-1")).To(BeTrue(),
				"the edges are judged against the board the whole batch would leave")
		})

		It("takes them in any order, a dependency being on any task of the file or the board", func() {
			got := invoke(args("add", "-f", file("phase.yaml", `tasks:
  - {id: T-1, title: the last to start, dependencies: [T-3, S1], conflicts: [T-2]}
  - {id: T-2, title: the second, dependencies: [t-3], conflicts: [T-1]}
  - {id: T-3, title: the first to start}
`))...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("added 3 tasks: T-1, T-2, T-3\n"))
			Expect(defOf("T-1").Dependencies).To(Equal([]string{"T-3", "S1"}))
			Expect(defOf("T-2").DependsOn("T-3")).To(BeTrue())
			Expect(defOf("T-2").Conflicts).To(Equal([]string{"T-1"}))
		})

		It("refuses a loop inside the file as the cycle it is", func() {
			before := tip()
			got := invoke(args("add", "-f", file("phase.yaml", `tasks:
  - {id: T-1, title: the first, dependencies: [T-3]}
  - {id: T-2, title: the second, dependencies: [T-1]}
  - {id: T-3, title: the third, dependencies: [T-2]}
`))...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err).To(MatchError(ContainSubstring("adding the 3 tasks in")))
			Expect(got.err).To(MatchError(ContainSubstring("cycle: T-1 -> T-3 -> T-2 -> T-1")))
			Expect(tip()).To(Equal(before))
		})

		// One move of the branch is what lets a task name one written after it:
		// nobody can read the log with the first in it and not the second.
		It("lands in one move of the branch, however many tasks it holds", func() {
			moves := func() int {
				return len(strings.Split(git(repo, "reflog", "show", task.BranchRef(task.DefaultBranch)), "\n"))
			}
			before := moves()
			Expect(invoke(args("add", "-f", file("phase.yaml", `tasks:
  - {id: T-1, title: the first, dependencies: [T-2], conflicts: [T-3]}
  - {id: T-2, title: the second}
  - {id: T-3, title: the third}
`))...).code).To(Equal(0))
			Expect(moves()).To(Equal(before + 1))
		})

		Describe("of several documents", func() {
			It("is one load, whatever each of them holds", func() {
				got := invoke(args("add", "-f", file("phase.yaml", `---
id: T-1
title: the first
dependencies: [T-3]
---
tasks:
  - {id: T-2, title: the second}
  - {id: T-3, title: the third, dependencies: [T-4]}
---
# nothing here
---
id: T-4
title: the fourth
---
`))...)
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				Expect(got.stdout).To(Equal("added 4 tasks: T-1, T-2, T-3, T-4\n"))
				Expect(defOf("T-1").DependsOn("T-3")).To(BeTrue())
			})

			DescribeTable("writes nothing when an entry is refused, naming the document and the entry",
				func(second string, matches ...string) {
					before := tip()
					got := invoke(args("add", "-f", file("phase.yaml", "id: T-1\ntitle: t\n---\n---\n"+second))...)
					Expect(got.code).To(Equal(2), "error: %v", got.err)
					for _, match := range matches {
						Expect(got.err).To(MatchError(ContainSubstring(match)))
					}
					Expect(tip()).To(Equal(before))
				},
				Entry("a key nothing is written with", "id: T-2\ntitel: t\n",
					"the task in document 3 of", `"titel"`, "line 6"),
				Entry("one in a list", "tasks:\n  - {id: T-2, title: t}\n  - {id: T-3}\n",
					"task 2 of document 3 of", "states no title"),
				Entry("a dependency nothing declares", "tasks:\n  - {id: T-2, title: t}\n  - {id: T-3, title: t, dependencies: [BC-9]}\n",
					"adding task 2 of document 3 of", "BC-9, which no definition declares"),
				Entry("a conflict nothing declares", "tasks:\n  - {id: T-2, title: t}\n  - {id: T-3, title: t, conflicts: [BC-9]}\n",
					"adding task 2 of document 3 of", "BC-9, which no definition declares"),
				Entry("one behind a task that states a conflict",
					"tasks:\n  - {id: T-2, title: t, conflicts: [T-1]}\n  - {id: T-3, title: t, dependencies: [BC-9]}\n",
					"adding task 2 of document 3 of", "BC-9, which no definition declares"),
				Entry("an id an earlier document used", "id: t-1\ntitle: t\n",
					"adding the task in document 3 of", "already holds T-1"),
			)

			It("says nothing of documents where only one of them states anything", func() {
				got := invoke(args("add", "-f", file("one.yaml", "---\nid: T-1\ntitel: t\n---\n"))...)
				Expect(got.err).To(MatchError(ContainSubstring("the task in ")))
				Expect(got.err).NotTo(MatchError(ContainSubstring("document")))
			})

			// The settable half of a whole board, joined and read back. The ids sort
			// in another order than the dependencies run.
			It("reads what show --spec wrote for every task, joined by ---, onto an empty board", func() {
				Expect(invoke(args("add", "-f", file("phase.yaml", list(`  - id: A-3
    title: the last
    tags: {unit: A}
    dependencies: [T-1, S2]
    conflicts: [T-2]
`)))...).code).To(Equal(0))
				ids := []string{"A-3", "S1", "S2", "T-1", "T-2"}
				specs := make([]string, 0, len(ids))
				for _, id := range ids {
					specs = append(specs, invoke(args("show", id, "--spec")...).stdout)
				}

				another := emptyRepo()
				got := invokeWithStdin(strings.Join(specs, "---\n"), "--repo", another, "--actor", "the specs", "add", "-f", "-")
				Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
				for i, id := range ids {
					Expect(invoke("--repo", another, "show", id, "--spec").stdout).To(Equal(specs[i]))
				}
			})
		})

		It("reads standard input for -", func() {
			got := invokeWithStdin("id: T-9\ntitle: from a pipe\n", args("add", "-f", "-")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(defOf("T-9").Title).To(Equal("from a pipe"))
		})

		DescribeTable("refuses a file shaped a way nothing reads",
			func(body string, matches ...string) {
				before := tip()
				got := invoke(args("add", "-f", file("t.yaml", body))...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				for _, match := range matches {
					Expect(got.err.Error()).To(ContainSubstring(match))
				}
				Expect(tip()).To(Equal(before))
			},
			Entry("one that states nothing", "", "states nothing"),
			Entry("one that states a list at the top", "- id: T-9\n  title: t\n", "is a list"),
			Entry("one whose tasks: holds a mapping", "tasks:\n  T-9: t\n", "rather than a list"),
			Entry("one whose tasks: holds nothing", "tasks: []\n", "holds no task"),
			Entry("one whose documents are all empty", "---\n---\n# nothing here\n---\n", "states nothing"),
			Entry("a second document that is a value", "id: T-9\ntitle: t\n---\nnull\n", "document 2 of", "is a value"),
			Entry("a second document that does not parse", "id: T-9\ntitle: t\n---\nid: [\n", "document 2 of", "does not read as YAML"),
			Entry("a second document that states a key twice", "id: T-9\ntitle: t\n---\nid: T-10\ntitle: t\ntitle: u\n", "document 2 of", `"title" twice`),
			Entry("a second document that names an anchor of the first", "id: T-9\ntitle: &t one\n---\nid: T-10\ntitle: *t\n",
				"document 2 of", `the anchor "t" on line 5`),
			Entry("a task with no id", "title: the retired-shard check\n", "names no id"),
			Entry("a task with no title", "id: T-9\n", "states no title"),
			Entry("an entry of a list that is not a mapping", list("  - T-3\n"), "task 3", "is a value"),
		)

		It("names a file of one document by its name alone, where that does not parse", func() {
			path := file("t.yaml", "id: [\n")
			got := invoke(args("add", "-f", path)...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err).To(MatchError(HavePrefix(path + " does not read as YAML")))
		})

		It("reads an anchor within its own document, whatever another calls one", func() {
			got := invoke(args("add", "-f", file("t.yaml",
				"id: T-9\ntitle: &t one\ntags: {name: *t}\n---\nid: T-10\ntitle: &t two\ntags: {name: *t}\n"))...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(defOf("T-9").Tags).To(HaveKeyWithValue("name", "one"))
			Expect(defOf("T-10").Tags).To(HaveKeyWithValue("name", "two"))
		})

		It("refuses the id and title on the command line beside -f", func() {
			got := invoke(args("add", "-f", file("t.yaml", "id: T-9\ntitle: t\n"), "T-10", "another")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("would be ignored"))
		})

		It("refuses --tag beside -f, the file stating its own tags", func() {
			got := invoke(args("add", "-f", file("t.yaml", "id: T-9\ntitle: t\n"), "--tag", "unit=T")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("would be ignored"))
		})

		It("refuses a call that states no task at all", func() {
			got := invoke(args("add")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
		})
	})

	// A defect anywhere in a list leaves NOTHING written, rather than two
	// hundred and ninety-nine tasks and no way to tell which.
	Describe("a list is validated whole and written whole", func() {
		DescribeTable("writes nothing when one entry of a list is refused",
			func(third string, matches ...string) {
				before := tip()
				got := invoke(args("add", "-f", file("phase.yaml", list(third)))...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				for _, match := range matches {
					Expect(got.err.Error()).To(ContainSubstring(match))
				}
				Expect(tip()).To(Equal(before), "the two good entries are not on the board either")
				Expect(invoke(args("show", "T-1")...).stdout).To(ContainSubstring("state: unadded"))
			},
			Entry("a key nothing is written with, naming the entry and the line",
				"  - id: T-3\n    titel: the third\n", "task 3", `"titel"`, "line 9"),
			Entry("a criterion's key, naming the criterion inside the entry",
				"  - id: T-3\n    title: the third\n    criteria:\n      - name: done\n        txt: it is done\n",
				"criterion 1 of task 3", `"txt"`),
			Entry("an entry with no title, naming the entry",
				"  - id: T-3\n", "task 3", "states no title"),
			Entry("an id the file itself already used",
				"  - id: t-1\n    title: another first\n", "already holds T-1"),
			Entry("an id the board already holds",
				"  - id: S1\n    title: a second S1\n", "adding task 3 of", "already holds S1"),
			Entry("a dependency no definition declares",
				"  - id: T-3\n    title: the third\n    dependencies: [T-404]\n", "T-404", "no definition declares"),
			Entry("a dependency on itself",
				"  - id: T-3\n    title: the third\n    dependencies: [t-3]\n", "cannot wait for itself"),
		)
	})

	// A file is untrusted, and so is the error a decoder makes about one: a
	// YAML decoder reports the value it could not convert, with the value in it,
	// so a message that wrapped that error raw would hand the file's own escapes
	// to the terminal from inside the refusal.
	Describe("a decoder's error about a file", func() {
		// A file cannot carry a RAW escape -- the scanner refuses a control
		// character in the stream -- but it can ask for one: `\e` in a
		// double-quoted scalar is ESC, and a decoder that then cannot convert
		// the value reports the value, escape and all.
		const asked = `"\e[2Kgone"`

		It("neutralizes the bytes the decoder quotes back", func() {
			got := invoke(args("add", "-f", file("t.yaml", "id: T-9\ntitle: t\ncriteria: "+asked+"\n"))...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).NotTo(ContainSubstring("\x1b"),
				"the escape reached the terminal through the message that was refusing it")
			Expect(got.err.Error()).To(ContainSubstring(`\x1b`),
				"what was there is said rather than done")
		})

		It("refuses a file carrying a raw control character, which the scanner answers for", func() {
			got := invoke(args("add", "-f", file("t.yaml", "id: T-9\ntitle: \"\x1b[2K\"\n"))...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).NotTo(ContainSubstring("\x1b"))
		})

		// yaml names the destination type rather than the key, which is the one
		// thing taking the error apart cannot fix; the entry and the line are
		// what locate it in a file of three hundred.
		It("still names the entry, the line and what was wanted", func() {
			got := invoke(args("add", "-f", file("phase.yaml", list("  - id: T-3\n    title: t\n    criteria: 7\n")))...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("task 3 of"))
			Expect(got.err.Error()).To(ContainSubstring("line 10"))
			Expect(got.err.Error()).To(ContainSubstring("Criterion"))
		})

		It("bounds it, a value as long as the file making an error as long as it", func() {
			got := invoke(args("add", "-f", file("t.yaml",
				"id: T-9\ntitle: t\ncriteria: \""+strings.Repeat("x", 200000)+"\"\n"))...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(len(got.err.Error())).To(BeNumerically("<", 2000))
		})

		It("leaves a well-formed file alone", func() {
			got := invoke(args("add", "-f", file("t.yaml", "id: T-9\ntitle: a title\n"))...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("added T-9: a title\n"))
		})

		// The same shape in the other file a -f reads, and it is the widest of
		// the three: a result's data map is free-form by design, so a value
		// the decoder cannot read into one is quoted back with the value in
		// it. Both verbs read that file, so both are pinned.
		DescribeTable("neutralizes the results file too",
			func(verb, name string) {
				Expect(invoke(args("start", "S1")...).code).To(Equal(0))

				body := "results:\n  - criterion: suite\n    data: " + asked + "\n"
				got := invoke(args(verb, "S1", "-f", file(name, body))...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.err.Error()).NotTo(ContainSubstring("\x1b"),
					"the escape reached the terminal through the message that was refusing it")
				Expect(got.err.Error()).To(ContainSubstring(`\x1b`),
					"what was there is said rather than done")
			},
			Entry("as record reads it", "record", "r.yaml"),
			Entry("as close reads it", "close", "r2.yaml"),
		)
	})

	// A misspelled key that was silently ignored would leave a field empty and
	// nobody would notice. It is refused by name, and the refusal says where.
	Describe("an unknown key is refused", func() {
		DescribeTable("names the key, where it is and what the keys are",
			func(body string, matches ...string) {
				got := invoke(args("add", "-f", file("t.yaml", body))...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				for _, match := range matches {
					Expect(got.err.Error()).To(ContainSubstring(match))
				}
			},
			Entry("a misspelled task key", "id: T-9\ntitel: the third\n",
				`"titel"`, "line 2", "id, title, tags, dependencies, conflicts, priority, criteria"),
			Entry("a misspelled criterion key",
				"id: T-9\ntitle: t\ncriteria:\n  - name: done\n    txt: it is done\n",
				`"txt"`, "criterion 1", "name, text, command"),
			Entry("a key only show writes, so that its output does not round-trip",
				"id: T-9\ntitle: t\nstate: done\n", `"state"`),
			Entry("tasks: beside a task's own keys", "id: T-9\ntitle: t\ntasks: []\n", `"id"`, "tasks"),
			Entry("a key that is not a name at all", "? [a, b]\n: c\n", "is not a name"),
		)

		It("refuses a task: key in a criteria file, the id being the command line's", func() {
			got := invoke(args("criteria", "S1", "-f",
				file("c.yaml", "task: S1\ncriteria:\n  - name: one\n    text: the first\n"))...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring(`"task"`))
		})
	})

	// The second of two lists under one key was dropped, and the verb said it had
	// taken the file.
	Describe("a key stated twice is refused", func() {
		DescribeTable("in every file a verb reads, naming the key and both lines, with nothing written",
			func(rest []string, body string, matches ...string) {
				Expect(invoke(args("start", "S1")...).code).To(Equal(0))
				before := tip()
				got := invoke(args(append(rest, "-f", file("f.yaml", body))...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				for _, match := range matches {
					Expect(got.err).To(MatchError(ContainSubstring(match)))
				}
				Expect(tip()).To(Equal(before))
			},
			Entry("two lists of tasks joined end to end", []string{"add"},
				"tasks:\n  - {id: T-8, title: one}\ntasks:\n  - {id: T-9, title: two}\n", `"tasks" twice`, "line 1", "line 3"),
			Entry("two lists of criteria", []string{"criteria", "S1"},
				"criteria:\n  - {name: one, text: t}\ncriteria:\n  - {name: two, text: t}\n", `"criteria" twice`, "line 1", "line 3"),
			Entry("two lists of results, as record reads them", []string{"record", "S1"},
				"results:\n  - {criterion: suite, data: {exit: 0}}\nresults:\n  - {criterion: suite, data: {exit: 1}}\n",
				`"results" twice`, "line 1", "line 3"),
			Entry("two lists of results, as close reads them", []string{"close", "S1"},
				"results:\n  - {criterion: suite, data: {exit: 0}}\nresults:\n  - {criterion: suite, data: {exit: 1}}\n",
				`"results" twice`, "line 1", "line 3"),
			Entry("a key of one task", []string{"add"}, "id: T-9\ntitle: one\ntitle: two\n", `"title" twice`, "line 2", "line 3"),
			Entry("a key far down in a result's data", []string{"record", "S1"},
				"results:\n  - criterion: suite\n    data:\n      runs:\n        - exit: 0\n          exit: 1\n", `"exit" twice`, "line 5", "line 6"),
			Entry("the second time through an alias", []string{"record", "S1"},
				"results:\n  - criterion: suite\n    data: {&k exit: 0, *k : 1}\n", `"exit" twice`, "line 3"),
		)

		It("takes one key in two mappings, and a merged one stated over", func() {
			got := invoke(args("record", "S1", "-f", file("r.yaml",
				"results:\n  - criterion: suite\n    data: {base: &b {exit: 0}, run: {<<: *b, exit: 1}}\n"))...)
			Expect(got.err).To(MatchError(task.ErrRefused), "read, and then refused by the gate: nobody has started S1")
		})
	})

	// Each of these is one list about one task, so a second document has no
	// meaning a reader could take, and skipping it would say nothing.
	DescribeTable("a file of criteria or of results holds one document",
		func(rest []string, body string) {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			before := tip()
			got := invoke(args(append(rest, "-f", file("two.yaml", body+"---\n"+body))...)...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err).To(MatchError(ContainSubstring("more than one YAML document")))
			Expect(tip()).To(Equal(before))
		},
		Entry("as criteria reads it", []string{"criteria", "S1"}, "criteria:\n  - {name: one, text: the first}\n"),
		Entry("as record reads it", []string{"record", "S1"}, "results:\n  - {criterion: suite, data: {exit: 0}}\n"),
		Entry("as close reads it", []string{"close", "S1"}, "results:\n  - {criterion: suite, data: {exit: 0}}\n"),
	)

	// Nothing stores where a file was.
	Describe("the content is recorded, never the path", func() {
		It("holds the task after the file it came from is deleted", func() {
			path := file("t-9.yaml", "id: T-9\ntitle: the retired-shard check\n")
			Expect(invoke(args("add", "-f", path)...).code).To(Equal(0))

			Expect(os.Remove(path)).To(Succeed())
			Expect(defOf("T-9").Title).To(Equal("the retired-shard check"))
		})

		It("is a duplicate-id error for tasks that state a conflict too", func() {
			path := file("two.yaml", "tasks:\n  - {id: T-1, title: a, conflicts: [T-2]}\n  - {id: T-2, title: b}\n")
			Expect(invoke(args("add", "-f", path)...).code).To(Equal(0))

			got := invoke(args("add", "-f", path)...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err).To(MatchError(And(ContainSubstring("adding task 1 of"), ContainSubstring("already holds T-1"))))
			Expect(got.err).NotTo(MatchError(ContainSubstring("already conflicts")))
		})

		It("is a duplicate-id error when the same file is fed again, not an update", func() {
			path := file("t-9.yaml", "id: T-9\ntitle: the retired-shard check\n")
			Expect(invoke(args("add", "-f", path)...).code).To(Equal(0))
			before := tip()

			got := invoke(args("add", "-f", path)...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("already holds T-9"))
			Expect(got.err.Error()).To(ContainSubstring("an update is depend, conflict, criteria or tag"))
			Expect(tip()).To(Equal(before))
		})

		It("does not take an edited file as an update either", func() {
			path := file("t-9.yaml", "id: T-9\ntitle: the retired-shard check\n")
			Expect(invoke(args("add", "-f", path)...).code).To(Equal(0))
			Expect(os.WriteFile(path, []byte("id: T-9\ntitle: something else entirely\n"), 0o600)).To(Succeed())

			Expect(invoke(args("add", "-f", path)...).code).To(Equal(2))
			Expect(defOf("T-9").Title).To(Equal("the retired-shard check"))
		})
	})

	Describe("add --tag", func() {
		It("states the tags at the same time as the task", func() {
			got := invoke(args("add", "T-9", "a title", "--tag", "unit=T", "--tag", "area=tooling")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("added T-9: a title\n"))
			Expect(defOf("T-9").Tags).To(Equal(map[string]string{"unit": "T", "area": "tooling"}))
		})

		DescribeTable("refuses a pair nothing could set",
			func(pair, match string) {
				got := invoke(args("add", "T-9", "a title", "--tag", pair)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				Expect(got.err.Error()).To(ContainSubstring(match))
			},
			Entry("one that is not a pair", "unit", "is not a pair"),
			Entry("one that names no key", "=T", "names no key"),
			Entry("one Kubernetes label semantics do not take", "a unit=T", "alphanumerics"),
		)

		It("refuses a key named twice, one act setting a tag once", func() {
			got := invoke(args("add", "T-9", "a title", "--tag", "unit=T", "--tag", "unit=S")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("twice"))
		})
	})

	Describe("depend", func() {
		BeforeEach(func() {
			Expect(invoke(args("add", "T-9", "a task that waits")...).code).To(Equal(0))
		})

		It("records the edge and echoes both tasks in the spelling the board holds", func() {
			got := invoke(args("depend", "t-9", "--on", "s1")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("added 1 dependency to T-9: S1\n"))
			Expect(defOf("T-9").DependsOn("S1")).To(BeTrue())
		})

		It("writes every edge --on names in one act", func() {
			got := invoke(args("depend", "T-9", "--on", "S1", "--on", "S2")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("added 2 dependencies to T-9: S1, S2\n"))
			Expect(defOf("T-9").Dependencies).To(HaveLen(2))
		})

		It("writes none of them when one is refused", func() {
			before := tip()

			got := invoke(args("depend", "T-9", "--on", "S1", "--on", "T-404")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(tip()).To(Equal(before))
			Expect(defOf("T-9").Dependencies).To(BeEmpty(), "the edge to S1 was not written either")
		})

		// --on is repeated rather than given as one comma-separated value, and
		// this is the reason: a comma is a character a task id may hold, so a
		// list cut on one would quietly make two ids out of one.
		It("takes an id holding a comma as one id", func() {
			Expect(invoke(args("add", "T-10,b", "an id with a comma in it")...).code).To(Equal(0))

			got := invoke(args("depend", "T-9", "--on", "T-10,b")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("added 1 dependency to T-9: T-10,b\n"))
			Expect(defOf("T-9").DependsOn("T-10,b")).To(BeTrue())
		})

		It("holds the task it was given, which is what a dependency is for", func() {
			Expect(invoke(args("criteria", "T-9", "--name", "done", "--text", "it is done")...).code).To(Equal(0))
			Expect(invoke(args("start", "T-9")...).code).To(Equal(0), "nothing holds it yet")

			Expect(invoke(args("stop", "T-9", "--reason", "it waits on S1 after all")...).code).To(Equal(0))
			Expect(invoke(args("depend", "T-9", "--on", "S1")...).code).To(Equal(0))

			got := invoke(args("start", "T-9")...)
			Expect(got.err).To(MatchError(task.ErrRefused))
			Expect(got.err.Error()).To(ContainSubstring("blocked:S1"))
		})

		DescribeTable("refuses an edge nothing could hold",
			func(rest []string, matches ...string) {
				before := tip()
				got := invoke(args(append([]string{"depend"}, rest...)...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				for _, match := range matches {
					Expect(got.err.Error()).To(ContainSubstring(match))
				}
				Expect(tip()).To(Equal(before))
			},
			Entry("one naming nothing to wait for", []string{"T-9"}, "--on names the task"),
			Entry("one on a task no definition declares",
				[]string{"T-9", "--on", "T-404"}, "no definition declares"),
			Entry("one on itself", []string{"T-9", "--on", "t-9"}, "cannot depend on itself"),
			Entry("one on a task the board does not hold",
				[]string{"T-404", "--on", "S1"}, "holds no task"),
		)

		It("refuses an edge the task already holds", func() {
			Expect(invoke(args("depend", "T-9", "--on", "S1")...).code).To(Equal(0))

			got := invoke(args("depend", "T-9", "--on", "s1")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("already depends on"))
		})

		// A cycle is refused where it is written, not reported later by
		// something that reads the graph: every task in a loop is held at
		// blocked for ever.
		It("refuses an edge that would close a cycle, naming the loop", func() {
			got := invoke(args("depend", "S1", "--on", "S2")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("cycle"))
			Expect(got.err.Error()).To(ContainSubstring("S1 -> S2 -> S1"))
		})
	})

	Describe("undepend", func() {
		It("drops the edge", func() {
			got := invoke(args("undepend", "s2", "--on", "s1")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("removed 1 dependency from S2: S1\n"))
			Expect(defOf("S2").Dependencies).To(BeEmpty())
		})

		It("refuses one the task does not hold, listing what it does", func() {
			before := tip()

			got := invoke(args("undepend", "S2", "--on", "T-404")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("it depends on S1"))
			Expect(tip()).To(Equal(before))
		})

		It("refuses a call naming nothing to remove", func() {
			Expect(invoke(args("undepend", "S2")...).code).To(Equal(2))
		})
	})

	Describe("criteria", func() {
		It("adds one criterion and leaves the list it already had standing", func() {
			got := invoke(args("criteria", "s1",
				"--name", "scripts",
				"--text", "verdicts.sh reads the new line format",
				"--command", "bash hack/verdicts.sh --check")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("added 1 criterion to S1: scripts\n"))

			def := defOf("S1")
			Expect(def.Criteria).To(HaveLen(3))
			Expect(def.Criteria[0].Name).To(Equal("suite"))
			Expect(def.Criteria[2].Name).To(Equal("scripts"))
			Expect(def.Criteria[2].Command).To(Equal("bash hack/verdicts.sh --check"))
		})

		It("takes a task out of draft, which is the whole of what it is for", func() {
			Expect(invoke(args("add", "T-9", "a task nobody has written criteria for")...).code).To(Equal(0))

			held := invoke(args("start", "T-9")...)
			Expect(held.err).To(MatchError(task.ErrRefused))
			Expect(held.err.Error()).To(ContainSubstring("incomplete"))

			Expect(invoke(args("criteria", "T-9", "--name", "done", "--text", "it is done")...).code).To(Equal(0))
			Expect(invoke(args("start", "T-9")...).code).To(Equal(0))
		})

		It("replaces the whole list from a file, which is how one is rewritten", func() {
			got := invoke(args("criteria", "S1", "-f", file("c.yaml", `criteria:
  - name: suite
    text: the suite is green, and the race detector with it
    command: make check
  - name: owner
    text: the owner has read the diff
`))...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("set 2 criteria on S1: suite, owner\n"))

			def := defOf("S1")
			Expect(def.Criteria).To(HaveLen(2))
			Expect(def.Criteria[0].Text).To(Equal("the suite is green, and the race detector with it"))
			_, held := def.Criterion("diff")
			Expect(held).To(BeFalse(), "the criterion the list no longer states is gone")
		})

		It("reads a criteria file from standard input for -", func() {
			got := invokeWithStdin("criteria:\n  - name: one\n    text: the first\n",
				args("criteria", "S1", "-f", "-")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(defOf("S1").Criteria).To(HaveLen(1))
		})

		It("refuses a name the task already declares, naming the form that rewrites one", func() {
			before := tip()

			got := invoke(args("criteria", "S1", "--name", "suite", "--text", "something else entirely")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("already declares a criterion called suite"))
			Expect(got.err.Error()).To(ContainSubstring("-f states the whole list"))
			Expect(tip()).To(Equal(before))
		})

		It("refuses to empty the list, a task with none being one nobody may start", func() {
			got := invoke(args("criteria", "S1", "-f", file("c.yaml", "criteria: []\n"))...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("holds no criterion"))
		})

		It("refuses a change under an acceptance that was pinned to it", func() {
			Expect(invoke(args("start", "S1")...).code).To(Equal(0))
			Expect(invoke(args("close", "S1",
				"--attest", "suite=the suite was green on 2026-12-15",
				"--attest", "diff=the owner read the diff")...).code).To(Equal(0))

			got := invoke(args("criteria", "S1", "--name", "scripts", "--text", "and this too")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("withdraw the judgment"))
		})

		DescribeTable("refuses a call that does not state a criterion",
			func(rest []string, matches ...string) {
				got := invoke(args(append([]string{"criteria"}, rest...)...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				for _, match := range matches {
					Expect(got.err.Error()).To(ContainSubstring(match))
				}
			},
			Entry("one stating nothing at all", []string{"S1"}, "--name and --text"),
			Entry("one with no name", []string{"S1", "--text", "it is done"}, "--name is required"),
			Entry("one with no text", []string{"S1", "--name", "done"}, "--text is required"),
			Entry("one on a task the board does not hold",
				[]string{"T-404", "--name", "done", "--text", "it is done"}, "holds no task"),
			Entry("an empty file", []string{"S1", "-f", "/dev/null"}, "states nothing"),
		)

		It("refuses --name beside -f, which states the whole list", func() {
			got := invoke(args("criteria", "S1",
				"-f", file("c.yaml", "criteria:\n  - name: one\n    text: the first\n"),
				"--name", "two")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("would be ignored"))
		})
	})

	Describe("tag and untag", func() {
		It("sets every pair in one act, reported in one order", func() {
			got := invoke(args("tag", "s1", "owner=nobody", "area=docs")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("set 2 tags on S1: area=docs, owner=nobody\n"))
			Expect(defOf("S1").Tags).To(Equal(map[string]string{"unit": "S", "area": "docs", "owner": "nobody"}))
		})

		It("replaces the value of a key the task already carries", func() {
			Expect(invoke(args("tag", "S1", "unit=Q")...).code).To(Equal(0))
			Expect(defOf("S1").Tags).To(HaveKeyWithValue("unit", "Q"))
		})

		It("takes an empty value, a tag that marks rather than measures", func() {
			got := invoke(args("tag", "S1", "ready=")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("set 1 tag on S1: ready=\n"))
			Expect(defOf("S1").Tags).To(HaveKeyWithValue("ready", ""))
		})

		It("removes a key, the key being what identifies a tag", func() {
			got := invoke(args("untag", "s1", "unit")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(Equal("removed 1 tag from S1: unit\n"))
			Expect(defOf("S1").Tags).NotTo(HaveKey("unit"))
		})

		DescribeTable("refuses an act nothing could carry out",
			func(rest []string, matches ...string) {
				before := tip()
				got := invoke(args(rest...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
				for _, match := range matches {
					Expect(got.err.Error()).To(ContainSubstring(match))
				}
				Expect(tip()).To(Equal(before))
			},
			Entry("a tag that is not a pair", []string{"tag", "S1", "unit"}, "is not a pair"),
			Entry("a tag key named twice",
				[]string{"tag", "S1", "unit=T", "unit=S"}, "names unit twice"),
			Entry("a tag on a task the board does not hold",
				[]string{"tag", "T-404", "unit=T"}, "holds no task"),
			Entry("a removal of a key the task does not carry",
				[]string{"untag", "S1", "area"}, "carries no tag", "it carries unit"),
			Entry("a removal naming one key twice",
				[]string{"untag", "S1", "unit", "unit"}, "names unit twice"),
			Entry("a removal on a task the board does not hold",
				[]string{"untag", "T-404", "unit"}, "holds no task"),
		)

		DescribeTable("takes a task and at least one argument", func(rest ...string) {
			Expect(invoke(args(rest...)...).code).To(Equal(2))
		},
			Entry("tag with no pair", "tag", "S1"),
			Entry("tag with no task", "tag"),
			Entry("untag with no key", "untag", "S1"),
			Entry("untag with no task", "untag"),
		)
	})

	// An event names the task, what happened, who did it and why, and the whole
	// argument for moving a definition into the log is that the log carries an
	// actor and a reason per change where a plan file's diff carries neither.
	Describe("--reason", func() {
		BeforeEach(func() {
			Expect(invoke(args("add", "T-9", "a task to change", "--tag", "unit=T")...).code).To(Equal(0))
			Expect(invoke(args("depend", "T-9", "--on", "S1")...).code).To(Equal(0))
		})

		DescribeTable("records why on the event the verb writes", func(rest ...string) {
			got := invoke(args(append(rest, "--reason", "the plan says so")...)...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(lastEvent(repo, "T-9").Reason).To(Equal("the plan says so"))
		},
			Entry("depend", "depend", "T-9", "--on", "S2"),
			Entry("undepend", "undepend", "T-9", "--on", "S1"),
			Entry("criteria", "criteria", "T-9", "--name", "done", "--text", "it is done"),
			Entry("tag", "tag", "T-9", "area=docs"),
			Entry("untag", "untag", "T-9", "unit"),
		)

		It("records it on add", func() {
			got := invoke(args("add", "T-10", "a title", "--reason", "the owner asked for it on 2026-12-15")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(lastEvent(repo, "T-10").Reason).To(Equal("the owner asked for it on 2026-12-15"))
		})

		It("records one reason for every task a file adds, the file being one act", func() {
			got := invoke(args("add", "-f", file("phase.yaml", list("")),
				"--reason", "phase 3 was planned on 2026-12-15")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(lastEvent(repo, "T-1").Reason).To(Equal("phase 3 was planned on 2026-12-15"))
			Expect(lastEvent(repo, "T-2").Reason).To(Equal("phase 3 was planned on 2026-12-15"))
		})

		// Optional, because capture must not need a sentence: a verb that
		// demanded one would collect ".".
		It("records none when none was given, and nothing pretends otherwise", func() {
			Expect(invoke(args("tag", "T-9", "area=docs")...).code).To(Equal(0))
			Expect(lastEvent(repo, "T-9").Reason).To(BeEmpty())
		})

		It("does not echo it back, the line reporting what changed", func() {
			got := invoke(args("tag", "T-9", "area=docs", "--reason", "the plan says so")...)
			Expect(got.stdout).To(Equal("set 1 tag on T-9: area=docs\n"))
		})
	})

	// Every event records who acted, and a call that does not say is the
	// caller's mistake rather than the board's answer.
	DescribeTable("exits 2 when no actor is given", func(rest ...string) {
		got := invoke(append([]string{"--repo", repo, "--log-level", "error"}, rest...)...)
		Expect(got.code).To(Equal(2), "error: %v", got.err)
		Expect(got.err.Error()).To(ContainSubstring("--actor"))
	},
		Entry("add", "add", "T-9", "a title"),
		Entry("depend", "depend", "S2", "--on", "S1"),
		Entry("undepend", "undepend", "S2", "--on", "S1"),
		Entry("criteria", "criteria", "S1", "--name", "done", "--text", "it is done"),
		Entry("tag", "tag", "S1", "unit=T"),
		Entry("untag", "untag", "S1", "unit"),
	)

	// A write that created the branch it could not find would turn a mistyped
	// --branch into a second, empty board beside the real one.
	DescribeTable("refuses on a repository with no log, naming the verb that makes one",
		func(rest ...string) {
			unopened := unopenedRepo()
			at = []string{"--repo", unopened, "--actor", "the specs", "--log-level", "error"}

			got := invoke(args(rest...)...)
			Expect(got.err).To(MatchError(task.ErrRefMissing))
			Expect(got.err.Error()).To(ContainSubstring("pitmaster init"))
			Expect(git(unopened, "branch", "--list", task.DefaultBranch)).To(BeEmpty())
		},
		Entry("depend", "depend", "S2", "--on", "S1"),
		Entry("undepend", "undepend", "S2", "--on", "S1"),
		Entry("criteria", "criteria", "S1", "--name", "done", "--text", "it is done"),
		Entry("tag", "tag", "S1", "unit=T"),
		Entry("untag", "untag", "S1", "unit"),
	)

	It("writes no file in the tracked repository, whatever it was given", func() {
		Expect(invoke(args("add", "-f", file("t.yaml", "id: T-9\ntitle: a title\n"))...).code).To(Equal(0))
		Expect(invoke(args("depend", "T-9", "--on", "S1")...).code).To(Equal(0))
		Expect(invoke(args("criteria", "T-9", "--name", "done", "--text", "it is done")...).code).To(Equal(0))
		Expect(invoke(args("tag", "T-9", "unit=T")...).code).To(Equal(0))
		Expect(invoke(args("untag", "T-9", "unit")...).code).To(Equal(0))
		Expect(invoke(args("undepend", "T-9", "--on", "S1")...).code).To(Equal(0))

		Expect(git(repo, "status", "--porcelain")).To(BeEmpty())
	})
})
