package task_test

import (
	"encoding/json"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"github.com/jhoblitt/pitmaster/internal/task"
)

var _ = Describe("an event", func() {
	Describe("Encode and Decode", func() {
		It("round-trips every field, the schema version included", func() {
			e := task.Event{
				Task: "T-9", Kind: task.Added, Actor: "the controller", Reason: "planned",
				Title:        "the schedule harness's parts-retired check",
				Tags:         []task.Tag{{Key: "area", Value: "tooling"}, {Key: "unit", Value: "T"}},
				Dependencies: []string{"V33"},
				Criteria: []task.Criterion{
					{Name: "gc-column", Text: "the GC column sums the shards", Command: "go test ./hack/olhsched"},
				},
				Parent: "deadbeef",
			}

			line, err := e.Encode()
			Expect(err).NotTo(HaveOccurred())
			Expect(string(line)).To(ContainSubstring(`"v":2`))

			back, err := task.Decode(line)
			Expect(err).NotTo(HaveOccurred())
			Expect(back).To(Equal(e))
			Expect(back.ID()).To(Equal(e.ID()), "the id is not stable across the wire")
		})

		// The two lines are a log v0.31.0 wrote, which stamped every event 2.
		// An id is quoted by the parent of every later event, so a log somebody
		// already has is readable only while each line gives the id it was
		// appended under -- and an event of the same kind written today is the
		// same line, so a version 2 binary goes on reading the log it lands in.
		DescribeTable("reads and writes a kind version 2 holds exactly as version 2 does",
			func(line, id string) {
				e, err := task.Decode([]byte(line))
				Expect(err).NotTo(HaveOccurred())
				Expect(e.ID()).To(Equal(id))

				again, err := e.Encode()
				Expect(err).NotTo(HaveOccurred())
				Expect(string(again)).To(Equal(line))
			},
			Entry("a definition",
				`{"v":2,"task":"A-1","kind":"added","actor":"dana","title":"task A-1","tags":[{"key":"unit","value":"A"}],"parent":"ba329d11fbc8b72302b5a7cd6bbda88dc60e0fef"}`,
				"49bca180a149f31d57e1baccbe94faa668a84ec341b598afe7ab19b6fae2fae4"),
			Entry("an acceptance",
				`{"v":2,"task":"A-1","kind":"closed","actor":"dana","results":[{"criterion":"done","data":{"attest":"yes"}}],"criteria_pin":"1bd8096ff98c43db2bdd2e2ddccf61aa8d9e99543a425bf8ba5d55b634411cbc","parent":"9671c5f77278e49721e6cd89d72c017dcea080f1"}`,
				"295c3a5467cc18f1d32756b212b3143f4259071ed42309cb310c71eb0d27a4f9"),
		)

		// Version 2 has no rule for either kind, so a binary that knows only it
		// has to be told to stop rather than left to misread the task as live.
		DescribeTable("writes a kind version 2 does not hold at the version that does",
			func(kind task.EventKind) {
				line, err := act("T-9", kind).Encode()
				Expect(err).NotTo(HaveOccurred())
				Expect(string(line)).To(ContainSubstring(`"v":3`))

				back, err := task.Decode(line)
				Expect(err).NotTo(HaveOccurred())
				Expect(back).To(Equal(act("T-9", kind)))
			},
			Entry("a removal", task.Removed),
			Entry("a restore", task.Restored),
		)

		It("refuses a schema newer than this binary writes, and one older than it reads", func() {
			newer, err := task.Decode([]byte(`{"v":99,"task":"T-9","kind":"added"}`))
			Expect(newer).To(Equal(task.Event{}))
			Expect(err).To(MatchError(task.ErrSchemaTooNew))

			older, err := task.Decode([]byte(`{"v":1,"task":"T-9","kind":"registered"}`))
			Expect(older).To(Equal(task.Event{}))
			Expect(err).To(MatchError(task.ErrSchemaTooOld))

			missing, err := task.Decode([]byte(`{"task":"T-9","kind":"added"}`))
			Expect(missing).To(Equal(task.Event{}))
			Expect(err).To(MatchError(task.ErrSchemaMissing))
		})
	})

	Describe("what a decode refuses", func() {
		// The log is a branch and a branch is a thing people push to, so an
		// event comes off it as untrusted data. The constrained fields are
		// checked HERE, by the write path's own rules, which is what makes
		// "printable by construction" a fact every print site can rely on
		// rather than a hope one of them expresses.
		DescribeTable("an event whose constrained field nothing downstream could handle",
			func(line, expect string) {
				e, err := task.Decode([]byte(line))
				Expect(e).To(Equal(task.Event{}))
				Expect(err).To(MatchError(ContainSubstring(expect)))
			},
			Entry("an id carrying a control character",
				`{"v":2,"task":"T-\u001b[2K9","kind":"added"}`, "terminal acts on"),
			Entry("an id carrying the refusal separator",
				`{"v":2,"task":"start:T-9","kind":"added"}`, "refusal"),
			Entry("an actor carrying a control character",
				`{"v":2,"task":"T-9","kind":"started","actor":"a\u001bb"}`, "terminal acts on"),
			Entry("an actor carrying the refusal separator",
				`{"v":2,"task":"T-9","kind":"started","actor":"a:b"}`, "refusal"),
			Entry("a dependency that is not a task id",
				`{"v":2,"task":"T-9","kind":"depended","dependencies":["V 33"]}`, "shell splits"),
			Entry("a tag key that is not a name",
				`{"v":2,"task":"T-9","kind":"tagged","tags":[{"key":"-unit","value":"T"}]}`, "alphanumeric"),
			Entry("a criterion name carrying a control character",
				`{"v":2,"task":"T-9","kind":"criteria_set","criteria":[{"name":"a\u001bb","text":"t"}]}`, "terminal acts on"),
			Entry("a result naming a criterion no name could be",
				`{"v":2,"task":"T-9","kind":"recorded","results":[{"criterion":"a:b","data":{"exit":0}}]}`, "refusal"),
			Entry("an override a terminal would act on",
				`{"v":2,"task":"T-9","kind":"forced","overrides":"start:incomplete\u001b[2K"}`, "terminal acts on"),
		)

		It("refuses on the way IN as well, so no log can be written that cannot be read", func() {
			// The trap this closes: a write that admitted what a read refuses
			// leaves a log nothing can repair, because every verb decides
			// against a fold and the fold is what refuses. The rules are one
			// set, applied at both doors.
			repo := logRepo()
			l := openLog(repo, task.BranchRef(task.DefaultBranch))
			err := l.AppendAt(l.Tip(), task.Event{Task: "T-9", Kind: task.Started, Actor: "opus:worker-3"})
			Expect(err).To(MatchError(ContainSubstring("refusal")))

			events, readErr := l.Read()
			Expect(readErr).NotTo(HaveOccurred())
			Expect(events).To(BeEmpty(), "the log holds an event its own reader would refuse")
		})

		It("accepts a free-form field that carries an escape, which the rendering quotes", func() {
			// A title cannot be constrained -- it is prose -- so the decoder
			// takes it and every print site quotes and bounds it.
			e, err := task.Decode([]byte(`{"v":2,"task":"T-9","kind":"added","title":"a\u001b[2K title"}`))
			Expect(err).NotTo(HaveOccurred())
			Expect(e.Title).To(ContainSubstring("\x1b"))
			Expect(task.Shown(e.Title)).NotTo(ContainSubstring("\x1b"))
			Expect(task.Shown(e.Title)).To(ContainSubstring(`\x1b`))
		})
	})

	Describe("a result's evidence", func() {
		// The design's own close: what pitmaster understands on different
		// lines from what it merely stores.
		const recorded = `
- criterion: gc-column
  tree: 9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc
  data:
    exit: 0
    tail: |
      ok  github.com/jhoblitt/rgw-go/hack/olhsched/testdata  4.1s
- criterion: settings
  data:
    pr: jhoblitt/rgw-go#742
    setting: required status checks
    nested:
      anything: at all
`

		It("round-trips a free-form data map unread, and keeps the tree verbatim", func() {
			var results []task.Result
			Expect(yaml.Unmarshal([]byte(recorded), &results)).To(Succeed())

			e := task.Event{Task: "T-9", Kind: task.Recorded, Actor: "specs", Results: results}
			line, err := e.Encode()
			Expect(err).NotTo(HaveOccurred())

			back, err := task.Decode(line)
			Expect(err).NotTo(HaveOccurred())
			Expect(back.ID()).To(Equal(e.ID()),
				"the data re-rendered differently, so the log would read the event as edited")

			Expect(back.Results).To(HaveLen(2))
			Expect(back.Results[0].Tree).To(Equal("9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc"),
				"the tree is recorded as it was given")
			Expect(back.Results[0].Criterion).To(Equal("gc-column"), "a result names its criterion")
			Expect(back.Results[1].Data).To(HaveKeyWithValue("pr", "jhoblitt/rgw-go#742"))
			Expect(back.Results[1].Data).To(HaveKey("nested"), "a nested value is stored, not flattened")

			// `exit` is stored and never interpreted: what comes back is the
			// number as it was written, under a key nothing reads.
			Expect(jsonOf(back.Results[0].Data["exit"])).To(Equal("0"))
			Expect(back.Results[0].Data).To(HaveKeyWithValue("tail",
				ContainSubstring("ok  github.com/jhoblitt/rgw-go/hack/olhsched/testdata")))
		})

		It("keeps a large integer exactly, since the id is the hash of the rendering", func() {
			var results []task.Result
			Expect(yaml.Unmarshal([]byte("- criterion: c\n  data:\n    big: 9007199254740993\n"), &results)).To(Succeed())
			e := task.Event{Task: "T-9", Kind: task.Recorded, Actor: "specs", Results: results}

			line, err := e.Encode()
			Expect(err).NotTo(HaveOccurred())
			back, err := task.Decode(line)
			Expect(err).NotTo(HaveOccurred())
			Expect(jsonOf(back.Results[0].Data["big"])).To(Equal("9007199254740993"))
			Expect(back.ID()).To(Equal(e.ID()))
		})
	})

	Describe("the content id", func() {
		It("tells two events apart by every field it frames", func() {
			seen := map[string]string{}
			for name, e := range map[string]task.Event{
				"base":       {Task: "T-9", Kind: task.Added, Actor: "specs"},
				"task":       {Task: "T-10", Kind: task.Added, Actor: "specs"},
				"kind":       {Task: "T-9", Kind: task.Started, Actor: "specs"},
				"actor":      {Task: "T-9", Kind: task.Added, Actor: "somebody"},
				"reason":     {Task: "T-9", Kind: task.Added, Actor: "specs", Reason: "planned"},
				"title":      {Task: "T-9", Kind: task.Added, Actor: "specs", Title: "a title"},
				"tag":        {Task: "T-9", Kind: task.Added, Actor: "specs", Tags: []task.Tag{{Key: "unit", Value: "T"}}},
				"dependency": {Task: "T-9", Kind: task.Added, Actor: "specs", Dependencies: []string{"V33"}},
				"criterion":  {Task: "T-9", Kind: task.Added, Actor: "specs", Criteria: []task.Criterion{{Name: "c", Text: "t"}}},
				"result": {Task: "T-9", Kind: task.Added, Actor: "specs", Results: []task.Result{
					{Criterion: "c", Data: map[string]any{"exit": 0}},
				}},
				"data":     {Task: "T-9", Kind: task.Added, Actor: "specs", Results: []task.Result{{Criterion: "c", Data: map[string]any{"exit": 1}}}},
				"pin":      {Task: "T-9", Kind: task.Added, Actor: "specs", CriteriaPin: "abc"},
				"override": {Task: "T-9", Kind: task.Added, Actor: "specs", Overrides: "start:incomplete"},
				"parent":   {Task: "T-9", Kind: task.Added, Actor: "specs", Parent: "deadbeef"},
			} {
				id := e.ID()
				Expect(seen).NotTo(HaveKey(id), "%s and %s hash alike", name, seen[id])
				seen[id] = name
			}
		})

		It("frames a field, so two fields cannot be read as one", func() {
			// Task "ab" with kind "c" against task "a" with kind "bc": plain
			// concatenation gives both one rendering.
			Expect(task.Event{Task: "ab", Kind: "c"}.ID()).
				NotTo(Equal(task.Event{Task: "a", Kind: "bc"}.ID()))
		})

		It("reads a nil result list and an empty one as the same event", func() {
			nilled := task.Event{Task: "T-9", Kind: task.Recorded, Actor: "specs"}
			empty := task.Event{Task: "T-9", Kind: task.Recorded, Actor: "specs", Results: []task.Result{}}
			Expect(nilled.ID()).To(Equal(empty.ID()))
		})
	})
})

// jsonOf renders one value of a result's data map the way the canonical
// rendering does, which is how a spec asks what was stored without this
// package interpreting it.
func jsonOf(value any) string {
	out, err := json.Marshal(value)
	Expect(err).NotTo(HaveOccurred())
	return string(out)
}
