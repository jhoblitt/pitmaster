package task_test

import (
	"errors"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// The repositories the specs' pull requests merge into. Two of them, because
// a bare number collides across the three repositories this project's work
// lands in and the whole point of task.PR is that nothing here is a number.
const (
	recOwner = "jhoblitt"
	recHere  = "rgw-go"
	recThere = "ceph"
)

// recPR is a merged pull request of the tracked repository, merged after the
// specs' window starts, carrying no body and the answer a lookup has to give
// instead: nobody has edited this body, so whatever trailer the lookup read is
// the one the merge carried.
func recPR(number int) task.PR {
	return task.PR{
		Owner:       recOwner,
		Repo:        recHere,
		Number:      number,
		MergedAt:    recMerged,
		MergeCommit: "65ad26e2e6c",
		Edited:      task.Edit{Answered: true},
	}
}

// recMerged is when the specs' pull requests merged, and recSince a boundary
// before it. The two are a day apart so that a spec moving one of them past
// the other is saying something.
var (
	recMerged = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	recSince  = "2026-12-07T00:00:00Z"
)

// recLookup is the forge the specs answer for: merged pull requests by task,
// the ones whose trailers named a task no board holds, and the questions it
// was asked -- which is how a spec shows that a task was never looked up at
// all.
type recLookup struct {
	byTask   map[string][]task.PR
	misnamed []task.Misnamed
	err      error

	asked   []string
	unknown int
}

func (l *recLookup) MergedFor(id string) ([]task.PR, error) {
	l.asked = append(l.asked, id)
	if l.err != nil {
		return nil, l.err
	}
	return l.byTask[id], nil
}

func (l *recLookup) MergedNamingUnknown() ([]task.Misnamed, error) {
	l.unknown++
	if l.err != nil {
		return nil, l.err
	}
	return l.misnamed, nil
}

// recQuiet is a lookup that reports a merged pull request for every task the
// specs' board holds and no misnaming body, so that a spec asserting a finding
// is the only thing that produces one.
func recQuiet() *recLookup {
	return &recLookup{byTask: map[string][]task.PR{
		"V22": {recPR(669)},
		"V23": {recPR(670)},
		"S13": {recPR(671)},
	}}
}

// checked is the acceptance criteria the specs' tasks carry, and judged a
// second list, so that a spec can move the obligations a judgment was pinned
// to.
func checked() []task.Criterion {
	return []task.Criterion{{Name: "parity", Text: "the parity ledger holds the test", Command: "make check"}}
}

func judged() []task.Criterion {
	return []task.Criterion{{Name: "parity", Text: "the parity ledger holds the test, and a reviewer said so"}}
}

// recAdded is the events that put the specs' three tasks on the board: V23
// waits on V22, and each carries criteria.
func recAdded() []task.Event {
	return []task.Event{
		task.AddEvent(task.Def{ID: "V22", Title: "the versioned write path", Tags: map[string]string{"unit": "V"}, Criteria: checked()}, "the owner", ""),
		task.AddEvent(task.Def{ID: "V23", Title: "the versioned read path", Tags: map[string]string{"unit": "V"}, Criteria: checked(), Dependencies: []string{"V22"}}, "the owner", ""),
		task.AddEvent(task.Def{ID: "S13", Title: "copy the keys", Tags: map[string]string{"unit": "S"}, Criteria: checked()}, "the owner", ""),
	}
}

// recRecords is the records of a board that reconciles clean, with the events
// given folded into it after the three tasks exist.
func recRecords(events ...task.Event) task.Records {
	return task.Records{Events: append(recAdded(), events...)}
}

// recClosed is the acts that take a task to accepted, pinning the criteria the
// judgment was made against.
func recClosed(id string, criteria []task.Criterion) []task.Event {
	return []task.Event{
		{Task: id, Kind: task.Started, Actor: "an agent"},
		{
			Task: id, Kind: task.Closed, Actor: "an agent",
			CriteriaPin: task.CriteriaPin(id, criteria),
			Results:     []task.Result{{Criterion: criteria[0].Name, Data: map[string]any{"exit": 0}}},
		},
	}
}

// register puts a task on a log, which is what a sync spec needs before a
// shipment can be recorded against it.
func register(l *task.Log, id string) {
	GinkgoHelper()
	Expect(l.AppendAt(l.Tip(), task.AddEvent(task.Def{ID: id, Title: id, Criteria: checked()}, "the owner", ""))).
		To(Succeed())
}

// stateOf is what the log says about one task.
func stateOf(l *task.Log, id string) task.State {
	GinkgoHelper()
	events, err := l.Read()
	Expect(err).NotTo(HaveOccurred())
	return task.Fold(events).State(id)
}

// recReconcile reconciles and fails the spec on an error, which is the shape
// of every spec that is about a finding rather than about a lookup that
// could not answer.
func recReconcile(r task.Records, prs task.PRLookup) []task.Finding {
	GinkgoHelper()
	findings, err := task.Reconcile(r, prs)
	Expect(err).NotTo(HaveOccurred())
	return findings
}

// recKinds is the kind of every finding, in the order they came back, so a
// spec can say what a reconciliation reported and what it did not.
func recKinds(findings []task.Finding) []task.FindingKind {
	kinds := make([]task.FindingKind, 0, len(findings))
	for _, f := range findings {
		kinds = append(kinds, f.Kind)
	}
	return kinds
}

// recOf is the findings of one kind.
func recOf(findings []task.Finding, kind task.FindingKind) []task.Finding {
	var out []task.Finding
	for _, f := range findings {
		if f.Kind == kind {
			out = append(out, f)
		}
	}
	return out
}

// recOne is the one finding of a kind, and a failure where there is not
// exactly one.
func recOne(findings []task.Finding, kind task.FindingKind) task.Finding {
	GinkgoHelper()
	of := recOf(findings, kind)
	Expect(of).To(HaveLen(1), "the %s findings among %v", kind, recKinds(findings))
	return of[0]
}

var _ = Describe("ParseTrailer", func() {
	It("reads the ids a body names", func() {
		tasks, none, err := task.ParseTrailer("the work\n\nTask: V22\n")
		Expect(err).NotTo(HaveOccurred())
		Expect(tasks).To(Equal([]string{"V22"}))
		Expect(none).To(BeEmpty())
	})

	It("reads several ids from one trailer, in the order written", func() {
		tasks, _, err := task.ParseTrailer("Task: V23, V22\n")
		Expect(err).NotTo(HaveOccurred())
		Expect(tasks).To(Equal([]string{"V23", "V22"}))
	})

	It("reads several trailers and names each task once", func() {
		tasks, _, err := task.ParseTrailer("Task: V22\nTask: S13\nTask: V22\n")
		Expect(err).NotTo(HaveOccurred())
		Expect(tasks).To(Equal([]string{"V22", "S13"}))
	})

	It("reads a body whose lines end in carriage returns, which is what the forge serves", func() {
		tasks, _, err := task.ParseTrailer("the work\r\n\r\nTask: V22\r\n")
		Expect(err).NotTo(HaveOccurred())
		Expect(tasks).To(Equal([]string{"V22"}))
	})

	It("reads the label whatever its case, and ignores the space around a value", func() {
		tasks, _, err := task.ParseTrailer("task:   V22  \n")
		Expect(err).NotTo(HaveOccurred())
		Expect(tasks).To(Equal([]string{"V22"}))
	})

	// The parentheses are not a syntax a reader has to learn. They are how a
	// category holding a comma survives the split into fields, and a bare
	// category is what somebody told to supply one actually types.
	DescribeTable("reads none with its category, parenthesised or not",
		func(body string, want []string) {
			tasks, none, err := task.ParseTrailer(body)
			Expect(err).NotTo(HaveOccurred())
			Expect(tasks).To(BeEmpty())
			Expect(none).To(Equal(want))
		},
		Entry("in parentheses", "Task: none (plan)\n", []string{"plan"}),
		Entry("as the message tells a reader to write it", "Task: none plan\n", []string{"plan"}),
		Entry("the category the first reader to meet this typed", "Task: none docs\n", []string{"docs"}),
		Entry("more than one, which is what the parentheses are for",
			"Task: none (plan, registry)\n", []string{"plan, registry"}),
		Entry("a category carrying a reason after it",
			"Task: none other: the release workflow needed a tag\n",
			[]string{"other: the release workflow needed a tag"}),
		Entry("with no space before the parenthesis", "Task: none(plan)\n", []string{"plan"}),
	)

	It("refuses a bare none, because the category is what keeps none from being the one-call fix", func() {
		_, _, err := task.ParseTrailer("Task: none\n")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("category"))
	})

	// The defect the message had: it asked for a category and left the shape to
	// be guessed, and the guess was refused a second time by the id validator,
	// about a task id nobody had written.
	It("shows a form that works, and that form parses", func() {
		_, _, err := task.ParseTrailer("Task: none\n")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("task: none plan"))

		_, none, parsed := task.ParseTrailer("Task: none plan\n")
		Expect(parsed).NotTo(HaveOccurred())
		Expect(none).To(Equal([]string{"plan"}))
	})

	It("reads a word that merely begins with none as the task id it is", func() {
		tasks, none, err := task.ParseTrailer("Task: nonesuch\n")
		Expect(err).NotTo(HaveOccurred())
		Expect(tasks).To(Equal([]string{"nonesuch"}))
		Expect(none).To(BeEmpty())
	})

	It("refuses a comma after an unparenthesised category, which names a task beside it", func() {
		_, _, err := task.ParseTrailer("Task: none plan, registry\n")
		Expect(err).To(MatchError(ContainSubstring("does both")))
	})

	It("refuses a trailer that both names a task and says none", func() {
		_, _, err := task.ParseTrailer("Task: V22, none (plan)\n")
		Expect(err).To(HaveOccurred())
	})

	It("refuses a trailer that names nothing at all", func() {
		_, _, err := task.ParseTrailer("Task:\n")
		Expect(err).To(HaveOccurred())
	})

	It("reports a body carrying no trailer as naming nothing, which is the gate's refusal and not a parse error", func() {
		tasks, none, err := task.ParseTrailer("a body nobody wrote a trailer in\n")
		Expect(err).NotTo(HaveOccurred())
		Expect(tasks).To(BeEmpty())
		Expect(none).To(BeEmpty())
	})

	It("reads nothing out of a word that merely starts with the label", func() {
		tasks, _, err := task.ParseTrailer("Tasks: V22 and V23 are related\n")
		Expect(err).NotTo(HaveOccurred())
		Expect(tasks).To(BeEmpty())
	})
})

var _ = Describe("a trailer naming something that is not a task id", func() {
	// A pull request's body is written by whoever opened it, which makes it a
	// second untrusted source beside the log: the rule is that data from
	// outside this process is untrusted, and the forge is outside it.
	It("is a trailer that does not read, and the name is quoted in the refusal", func() {
		_, _, err := task.ParseTrailer("a change\n\nTask: V-9\x1b[2K\n")
		Expect(err).To(MatchError(ContainSubstring("terminal acts on")))
		Expect(err.Error()).NotTo(ContainSubstring("\x1b"))
		Expect(err.Error()).To(ContainSubstring(`\x1b`))
	})

	It("is reported for a name a refusal could not carry either", func() {
		_, _, err := task.ParseTrailer("a change\n\nTask: start:V-9\n")
		Expect(err).To(MatchError(ContainSubstring("refusal")))
	})
})

var _ = Describe("task.PR", func() {
	It("renders as owner/repo#number", func() {
		Expect(recPR(669).String()).To(Equal("jhoblitt/rgw-go#669"))
	})

	It("round-trips through ParsePR", func() {
		parsed, err := task.ParsePR("jhoblitt/ceph#1234")
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed).To(Equal(task.PR{Owner: recOwner, Repo: recThere, Number: 1234}))
	})

	It("refuses a bare number, because work lands in three repositories and the numbers collide", func() {
		_, err := task.ParsePR("669")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("owner/repo#number"))
	})

	It("refuses a number that is not one", func() {
		_, err := task.ParsePR("jhoblitt/rgw-go#six")
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("ExitCode", func() {
	It("is 1 when a finding is at or above error severity, which is the code a check that cannot fail would never return", func() {
		Expect(task.ExitCode([]task.Finding{
			{Kind: task.FindingVacuous, Severity: task.SeverityError},
		})).To(Equal(1))
	})

	It("is 0 over no findings at all", func() {
		Expect(task.ExitCode(nil)).To(Equal(0))
	})

	It("is 0 over warnings and notes, so a board with work awaiting acceptance is not red", func() {
		Expect(task.ExitCode([]task.Finding{
			{Kind: task.FindingUnaccepted, Severity: task.SeverityWarn},
			{Kind: task.FindingExempt, Severity: task.SeverityNote},
		})).To(Equal(0))
	})

	It("is 0 for a kind nobody has classified, which must neither fail a check nor pass as a note", func() {
		f := task.Finding{Kind: "something new", Task: "V22"}
		Expect(f.Severity).To(Equal(task.SeverityUnset))
		Expect(f.Level()).To(Equal(task.SeverityWarn))
		Expect(task.ExitCode([]task.Finding{f})).To(Equal(0))
	})

	It("is 1 for a finding whose producer set no severity and whose kind is an error", func() {
		f := task.Finding{Kind: task.FindingAbsent, Loc: "jhoblitt/rgw-go#669"}
		Expect(f.Severity).To(Equal(task.SeverityUnset))
		Expect(f.Level()).To(Equal(task.SeverityError))
		Expect(task.ExitCode([]task.Finding{f})).To(Equal(1))
	})

	It("reads the producer's severity where it set one", func() {
		f := task.Finding{Kind: task.FindingExempt, Severity: task.SeverityError}
		Expect(f.Level()).To(Equal(task.SeverityError))
	})
})

var _ = Describe("Severity", func() {
	It("renders as a word, so a report never prints a number nobody can read", func() {
		Expect(task.SeverityNote.String()).To(Equal("note"))
		Expect(task.SeverityWarn.String()).To(Equal("warn"))
		Expect(task.SeverityError.String()).To(Equal("error"))
	})
})

// recLog is a tracked repository with an empty log on its branch.
func recLog() *task.Log {
	GinkgoHelper()
	return openLog(logRepo(), task.BranchRef(task.DefaultBranch))
}

// recAppend appends events the way a verb of another file would have, for the
// states a sync spec starts from.
func recAppend(l *task.Log, events ...task.Event) {
	GinkgoHelper()
	for _, e := range events {
		Expect(l.AppendAt(l.Tip(), e)).To(Succeed())
	}
}

// recShipped is every Shipped event the log holds, which is what a spec about
// a second sync counts.
func recShipped(l *task.Log) []task.Event {
	GinkgoHelper()
	events, err := l.Read()
	Expect(err).NotTo(HaveOccurred())
	var shipped []task.Event
	for _, e := range events {
		if e.Kind == task.Shipped {
			shipped = append(shipped, e)
		}
	}
	return shipped
}

var _ = Describe("Sync", func() {
	var l *task.Log
	var lk *recLookup

	BeforeEach(func() {
		l = recLog()
		lk = &recLookup{byTask: map[string][]task.PR{}}
	})

	It("appends one Shipped event for a merged pull request naming the task, recording itself as the actor", func() {
		register(l, "V22")
		lk.byTask["V22"] = []task.PR{recPR(669)}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(HaveLen(1))
		Expect(appended[0].Kind).To(Equal(task.Shipped))
		Expect(appended[0].Task).To(Equal("V22"))
		Expect(appended[0].Actor).To(Equal(task.SyncActor))
		Expect(appended[0].Reason).To(ContainSubstring("jhoblitt/rgw-go#669"))
		Expect(stateOf(l, "V22").Status).To(Equal(task.StatusShipped))
	})

	It("is idempotent: a second run over the same merged pull request appends nothing", func() {
		register(l, "V22")
		lk.byTask["V22"] = []task.PR{recPR(669)}
		_, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())

		again, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(again).To(BeEmpty())
		Expect(recShipped(l)).To(HaveLen(1))
	})

	It("takes a Shipped event another writer worded differently as the same shipment", func() {
		register(l, "V22")
		recAppend(l, task.Event{
			Task: "V22", Kind: task.Shipped, Actor: "the migration",
			Reason: "backfilled from the reviewed table: jhoblitt/rgw-go#669 merged at 65ad26e on rgw-go-s3tests",
		})
		lk.byTask["V22"] = []task.PR{recPR(669)}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(BeEmpty())
		Expect(recShipped(l)).To(HaveLen(1))
	})

	It("appends a second Shipped event for a second pull request, because a task ships in as many as it takes", func() {
		register(l, "V22")
		lk.byTask["V22"] = []task.PR{recPR(669)}
		_, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())

		lk.byTask["V22"] = []task.PR{recPR(669), recPR(700)}
		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(HaveLen(1))
		Expect(appended[0].Reason).To(ContainSubstring("#700"))
		Expect(recShipped(l)).To(HaveLen(2))
	})

	It("never un-ships: a revert's own pull request is the next event and the first one stays", func() {
		register(l, "V22")
		lk.byTask["V22"] = []task.PR{recPR(669)}
		_, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())

		// The revert merges, naming the same task.
		lk.byTask["V22"] = []task.PR{recPR(669), recPR(701)}
		_, err = task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())

		reasons := make([]string, 0, 2)
		for _, e := range recShipped(l) {
			reasons = append(reasons, e.Reason)
		}
		Expect(strings.Join(reasons, " ")).To(ContainSubstring("#669"))
		Expect(stateOf(l, "V22").Status).To(Equal(task.StatusShipped))
	})

	It("records a follow-up that merged after acceptance and leaves the acceptance standing", func() {
		register(l, "V22")
		lk.byTask["V22"] = []task.PR{recPR(669)}
		_, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())

		recAppend(l, recClosed("V22", checked())...)
		Expect(stateOf(l, "V22").Status).To(Equal(task.StatusDone))

		// The follow-up merges after the acceptance.
		lk.byTask["V22"] = []task.PR{recPR(669), recPR(702)}
		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(HaveLen(1))
		Expect(appended[0].Reason).To(ContainSubstring("#702"))
		Expect(stateOf(l, "V22").Status).To(Equal(task.StatusDone))
	})

	It("leaves a pull request that merged before the boundary alone, since nothing before adoption named a task", func() {
		register(l, "V22")
		old := recPR(400)
		old.MergedAt = time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
		lk.byTask["V22"] = []task.PR{old}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(BeEmpty())
		Expect(stateOf(l, "V22").Status).To(Equal(task.StatusDraft))
	})

	It("refuses a pull request the lookup cannot date while a boundary holds, rather than minting a shipment from before adoption", func() {
		register(l, "V22")
		undated := recPR(669)
		undated.MergedAt = time.Time{}
		lk.byTask["V22"] = []task.PR{undated}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("jhoblitt/rgw-go#669"))
		Expect(appended).To(BeEmpty())
		Expect(recShipped(l)).To(BeEmpty())
	})

	It("ships an undated pull request where no boundary was given", func() {
		register(l, "V22")
		undated := recPR(669)
		undated.MergedAt = time.Time{}
		lk.byTask["V22"] = []task.PR{undated}

		appended, err := task.Sync(l, lk, "")
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(HaveLen(1))
	})

	It("refuses a boundary it cannot read", func() {
		register(l, "V22")
		_, err := task.Sync(l, lk, "yesterday")
		Expect(err).To(HaveOccurred())
	})

	It("refuses a pull request whose body at merge names another task, which is how a body edited after the merge would mint a shipment", func() {
		register(l, "V22")
		edited := recPR(669)
		edited.Body = "the work\n\nTask: S13\n"
		lk.byTask["V22"] = []task.PR{edited}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("V22"))
		Expect(appended).To(BeEmpty())
		Expect(recShipped(l)).To(BeEmpty())
	})

	It("ships a pull request whose body at merge names the task", func() {
		register(l, "V22")
		carried := recPR(669)
		carried.Body = "the work\n\nTask: V22\n"
		lk.byTask["V22"] = []task.PR{carried}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(HaveLen(1))
	})

	It("writes no shipment for a pull request whose body was edited after it merged, which is how a trailer added later would mint one", func() {
		register(l, "V22")
		edited := recPR(669)
		edited.Edited = task.Edit{Answered: true, At: recMerged.Add(time.Hour)}
		lk.byTask["V22"] = []task.PR{edited}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(BeEmpty())
		Expect(recShipped(l)).To(BeEmpty())
		Expect(stateOf(l, "V22").Status).To(Equal(task.StatusDraft))
	})

	// What the refusal COSTS is the other half of the rule. Failing the run on
	// one pull request would let anybody able to edit one merged body stop the
	// recording of every shipment for as long as they liked, and work merging
	// unrecorded is the failure this tool exists to end: the control against
	// one lie would become the lever against the whole record.
	It("skips that one and ships every other pull request in the window", func() {
		register(l, "V22")
		register(l, "V23")
		edited := recPR(669)
		edited.Edited = task.Edit{Answered: true, At: recMerged.Add(time.Hour)}
		lk.byTask["V22"] = []task.PR{edited}
		lk.byTask["V23"] = []task.PR{recPR(670)}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(HaveLen(1))
		Expect(appended[0].Task).To(Equal("V23"))
		Expect(stateOf(l, "V22").Status).To(Equal(task.StatusDraft))
		Expect(stateOf(l, "V23").Status).To(Equal(task.StatusShipped))
	})

	It("ships a pull request whose body was edited before it merged, which is the ordinary flow", func() {
		register(l, "V22")
		edited := recPR(669)
		edited.Edited = task.Edit{Answered: true, At: recMerged.Add(-time.Hour)}
		lk.byTask["V22"] = []task.PR{edited}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(HaveLen(1))
	})

	It("refuses a lookup that carries neither the body at merge nor when the body was last edited", func() {
		register(l, "V22")
		unanswered := recPR(669)
		unanswered.Edited = task.Edit{}
		lk.byTask["V22"] = []task.PR{unanswered}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("jhoblitt/rgw-go#669"))
		Expect(appended).To(BeEmpty())
		Expect(recShipped(l)).To(BeEmpty())
	})

	It("ships a pull request edited after the merge whose body at merge names the task, which is the stronger proof", func() {
		register(l, "V22")
		carried := recPR(669)
		carried.Body = "the work\n\nTask: V22\n"
		carried.Edited = task.Edit{Answered: true, At: recMerged.Add(time.Hour)}
		lk.byTask["V22"] = []task.PR{carried}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(HaveLen(1))
	})

	It("refuses an edit it cannot place against a merge it cannot date", func() {
		register(l, "V22")
		undated := recPR(669)
		undated.MergedAt = time.Time{}
		undated.Edited = task.Edit{Answered: true, At: recMerged}
		lk.byTask["V22"] = []task.PR{undated}

		appended, err := task.Sync(l, lk, "")
		Expect(err).To(HaveOccurred())
		Expect(appended).To(BeEmpty())
	})

	It("asks only about the tasks the log holds, because it cannot invent the registration a shipment would need", func() {
		register(l, "V22")
		lk.byTask["S13"] = []task.PR{recPR(671)}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(BeEmpty())
		Expect(lk.asked).To(Equal([]string{"V22"}))
	})

	It("records nothing for a removed task and goes on to the next, and records it once it is restored", func() {
		register(l, "V22")
		register(l, "V23")
		recAppend(l, removed("V22", "nobody will do it"))
		lk.byTask["V22"] = []task.PR{recPR(669)}
		lk.byTask["V23"] = []task.PR{recPR(670)}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(HaveLen(1))
		Expect(appended[0].Task).To(Equal("V23"))
		Expect(lk.asked).To(Equal([]string{"V23"}))
		Expect(stateOf(l, "V22").Status).To(Equal(task.StatusRemoved))

		recAppend(l, restored("V22"))
		appended, err = task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(HaveLen(1))
		Expect(stateOf(l, "V22").Status).To(Equal(task.StatusShipped))
	})

	It("is an error, with nothing written, when the lookup cannot answer", func() {
		register(l, "V22")
		lk.err = errors.New("the forge said no")
		appended, err := task.Sync(l, lk, recSince)
		Expect(err).To(HaveOccurred())
		Expect(appended).To(BeEmpty())
		Expect(recShipped(l)).To(BeEmpty())
	})
})

var _ = Describe("Reconcile", func() {
	var lk *recLookup

	BeforeEach(func() {
		lk = recQuiet()
	})

	It("reports nothing about a board whose records and whose forge agree", func() {
		findings := recReconcile(recRecords(recClosed("V22", checked())...), lk)
		Expect(findings).To(BeEmpty())
		Expect(task.ExitCode(findings)).To(Equal(0))
	})

	Describe("a trailer naming a task on no board", func() {
		It("reports it at error severity, because the body asserts a task the board says does not exist", func() {
			lk.misnamed = []task.Misnamed{
				{PR: recPR(800), Named: []string{"V99"}},
				{PR: recPR(799), Named: []string{"F41x"}},
			}
			findings := recReconcile(recRecords(), lk)

			Expect(recKinds(findings)).To(Equal([]task.FindingKind{
				task.FindingAbsent, task.FindingAbsent,
			}))
			Expect(findings[0].Level()).To(Equal(task.SeverityError))
			Expect(findings[0].Loc).To(Equal("jhoblitt/rgw-go#799"), "the pull requests in a fixed order")
			Expect(findings[1].Loc).To(Equal("jhoblitt/rgw-go#800"))
			Expect(task.ExitCode(findings)).To(Equal(1))
		})

		It("names the ids the trailer named, which is the part a reader can act on", func() {
			lk.misnamed = []task.Misnamed{{PR: recPR(800), Named: []string{"F41x"}}}
			f := recOne(recReconcile(recRecords(), lk), task.FindingAbsent)
			Expect(f.Msg).To(ContainSubstring("F41x"))
		})

		It("says which of them were removed, a removed task being on no board either", func() {
			lk.misnamed = []task.Misnamed{{PR: recPR(800), Named: []string{"s13", "V99"}}}
			f := recOne(recReconcile(recRecords(removed("S13", "r")), lk), task.FindingAbsent)
			Expect(f.Level()).To(Equal(task.SeverityError))
			Expect(f.Msg).To(ContainSubstring(`names "s13", "V99", and no task of that name is on this board, "s13" having been removed from it`))
		})

		It("names the repository a pull request merged in, so three repositories' numbers cannot be confused", func() {
			lk.misnamed = []task.Misnamed{
				{PR: task.PR{Owner: recOwner, Repo: recThere, Number: 669, MergedAt: recMerged}, Named: []string{"V99"}},
			}
			Expect(recOne(recReconcile(recRecords(), lk), task.FindingAbsent).Loc).
				To(Equal("jhoblitt/ceph#669"))
		})
	})

	Describe("a merge that names no task", func() {
		// The owner's ruling of 2026-12-14, and the reason this change exists:
		// several independent things go on in one repository, and a pull
		// request that is nobody's scheduled task is not a defect. The lookup
		// reports no such merge at all, and a reconciliation over a lookup
		// reporting none is green.
		It("is not a finding of any severity", func() {
			findings := recReconcile(recRecords(), lk)
			Expect(findings).To(BeEmpty())
			Expect(task.ExitCode(findings)).To(Equal(0))
		})

		It("has no finding kind left to report it under", func() {
			// The kinds a reconciliation can produce, so that reinstating the
			// demand takes adding one back rather than setting a severity.
			for _, kind := range []task.FindingKind{
				task.FindingUnaccepted, task.FindingDrift, task.FindingForced,
				task.FindingDependent, task.FindingOverlap, task.FindingVacuous, task.FindingAbsent,
			} {
				Expect(string(kind)).NotTo(Equal("unattributed"))
				Expect(string(kind)).NotTo(Equal("nontask"))
			}
		})
	})

	Describe("vacuity", func() {
		It("reports a board with no task on it at error severity, because finding nothing to check is not finding nothing wrong", func() {
			lk.misnamed = []task.Misnamed{{PR: recPR(800), Named: []string{"V99"}}}

			findings := recReconcile(task.Records{}, lk)
			Expect(recKinds(findings)).To(Equal([]task.FindingKind{task.FindingVacuous}))
			Expect(findings[0].Msg).To(ContainSubstring("no task"))
			Expect(task.ExitCode(findings)).To(Equal(1))
		})

		It("asks the forge nothing and reports nothing else, so the one thing it has to say is not buried", func() {
			lk.misnamed = []task.Misnamed{{PR: recPR(800), Named: []string{"V99"}}}

			Expect(recReconcile(task.Records{}, lk)).To(HaveLen(1))
			Expect(lk.unknown).To(Equal(0))
			Expect(lk.asked).To(BeEmpty())
		})
	})

	Describe("a removed task", func() {
		// The override is one a live task is reported for: the record was made
		// against work nobody held, and nobody holds it still.
		It("is not one there is anything to report about", func() {
			over := task.Event{Task: "S13", Kind: task.Forced, Actor: "specs", Overrides: "unclaimed", Reason: "r"}
			Expect(recKinds(recReconcile(recRecords(over), lk))).To(Equal([]task.FindingKind{task.FindingForced}))
			Expect(recReconcile(recRecords(over, removed("S13", "r")), lk)).To(BeEmpty())
		})

		It("leaves nothing to check where every task is one, which is an error as an empty board is", func() {
			findings := recReconcile(recRecords(removed("V22", "r"), removed("V23", "r"), removed("S13", "r")), lk)
			Expect(recKinds(findings)).To(Equal([]task.FindingKind{task.FindingVacuous}))
			Expect(findings[0].Msg).To(ContainSubstring("every task this log holds was removed"))
			Expect(task.ExitCode(findings)).To(Equal(1))
		})
	})

	Describe("work that merged and was never accepted", func() {
		It("reports a shipped task nobody closed, naming the pull requests the log itself records", func() {
			findings := recReconcile(recRecords(
				task.Event{Task: "V22", Kind: task.Started, Actor: "an agent"},
				task.Event{Task: "V22", Kind: task.Shipped, Actor: task.SyncActor, Reason: recPR(669).String() + " merged"},
			), lk)

			f := recOne(findings, task.FindingUnaccepted)
			Expect(f.Task).To(Equal("V22"))
			Expect(f.Msg).To(ContainSubstring("jhoblitt/rgw-go#669"))
			Expect(lk.asked).To(BeEmpty(), "the merged pull requests are in the log already")
		})

		It("reports it again once whoever took it up to accept it has given it back", func() {
			taken := []task.Event{
				{Task: "V22", Kind: task.Shipped, Actor: task.SyncActor, Reason: recPR(669).String() + " merged"},
				{Task: "V22", Kind: task.Started, Actor: "dana"},
			}
			Expect(recReconcile(recRecords(taken...), lk)).NotTo(ContainElement(HaveField("Kind", task.FindingUnaccepted)))
			given := append(taken, task.Event{Task: "V22", Kind: task.Stopped, Actor: "dana", Reason: "somebody else will"})
			Expect(recOne(recReconcile(recRecords(given...), lk), task.FindingUnaccepted).Msg).To(ContainSubstring("jhoblitt/rgw-go#669"))
		})

		It("says who withdrew its acceptance and why, where it had one", func() {
			events := []task.Event{
				{Task: "V22", Kind: task.Shipped, Actor: task.SyncActor, Reason: recPR(669).String() + " merged"},
				{Task: "V22", Kind: task.Started, Actor: "dana"},
				{Task: "V22", Kind: task.Closed, Actor: "dana"},
				{Task: "V22", Kind: task.Retracted, Actor: "sam", Reason: "the code\nhas to change"},
				{Task: "V22", Kind: task.Stopped, Actor: "dana", Reason: "somebody else will"},
			}
			Expect(recOne(recReconcile(recRecords(events...), lk), task.FindingUnaccepted).Msg).To(Equal(
				"V22 merged in jhoblitt/rgw-go#669 and waits to be accepted or reworked," +
					` its acceptance withdrawn by sam: "the code\nhas to change"`))
			events[3].Reason = ""
			Expect(recOne(recReconcile(recRecords(events...), lk), task.FindingUnaccepted).Msg).To(
				HaveSuffix("withdrawn by sam: no reason was recorded"))
		})

		It("keeps it below error severity, so a board with work awaiting acceptance is not red", func() {
			findings := recReconcile(recRecords(
				task.Event{Task: "V22", Kind: task.Shipped, Actor: task.SyncActor, Reason: recPR(669).String() + " merged"},
			), lk)
			Expect(recOne(findings, task.FindingUnaccepted).Level()).To(Equal(task.SeverityWarn))
			Expect(task.ExitCode(findings)).To(Equal(0))
		})
	})

	Describe("a task completed with no pull request at all", func() {
		// The owner's second ruling of 2026-12-14. Reconfiguring a repository's
		// settings and changing a kernel's command line are real work that
		// merges nothing, and the acceptance gate has never asked for a merge
		// (gate.go, CloseRefusals), so nothing here may ask for one either.
		It("is not a finding, and the forge is not asked about it", func() {
			delete(lk.byTask, "V22")
			findings := recReconcile(recRecords(recClosed("V22", checked())...), lk)

			Expect(findings).To(BeEmpty())
			Expect(task.ExitCode(findings)).To(Equal(0))
			Expect(lk.asked).NotTo(ContainElement("V22"),
				"the forge has nothing to say about a task that merged nothing")
		})
	})

	Describe("a judgment and the criteria it was made against", func() {
		It("reports an accepted task whose criteria changed after the close", func() {
			events := append(recClosed("V22", checked()),
				task.CriteriaEvent("V22", judged(), "the owner", "a reviewer tightened it"))

			f := recOne(recReconcile(recRecords(events...), lk), task.FindingDrift)
			Expect(f.Task).To(Equal("V22"))
			Expect(f.Level()).To(Equal(task.SeverityWarn))
		})

		It("reports nothing where the close pinned the criteria that now stand", func() {
			Expect(recReconcile(recRecords(recClosed("V22", checked())...), lk)).To(BeEmpty())
		})

		It("reports nothing about a close that pinned nothing to compare", func() {
			events := []task.Event{
				{Task: "V22", Kind: task.Started, Actor: "an agent"},
				{Task: "V22", Kind: task.Closed, Actor: "an agent"},
			}
			Expect(recOf(recReconcile(recRecords(events...), lk), task.FindingDrift)).To(BeEmpty())
		})
	})

	Describe("an override that has not lapsed", func() {
		// A task with no criteria is what the start gate raises `incomplete`
		// over, which is the refusal these overrides name. The name is the fact
		// and not the act, so the acceptance gate raises the same one.
		forced := func() []task.Event {
			return []task.Event{
				task.AddEvent(task.Def{ID: "T-9", Title: "no criteria yet"}, "the owner", ""),
				{
					Task: "T-9", Kind: task.Forced, Actor: "the owner",
					Overrides: "incomplete", Reason: "the obligations are being written",
				},
			}
		}

		It("reports it, carrying the reason the force recorded", func() {
			f := recOne(recReconcile(recRecords(forced()...), lk), task.FindingForced)
			Expect(f.Task).To(Equal("T-9"))
			Expect(f.Msg).To(ContainSubstring("incomplete"))
			Expect(f.Msg).To(ContainSubstring("the obligations are being written"))
			Expect(f.Level()).To(Equal(task.SeverityWarn))
		})

		It("goes quiet once the refusal it named stops holding, with nobody acknowledging anything", func() {
			settled := append(forced(), task.CriteriaEvent("T-9", checked(), "the owner", ""))
			Expect(recOf(recReconcile(recRecords(settled...), lk), task.FindingForced)).To(BeEmpty())
		})
	})

	Describe("a withdrawn judgment", func() {
		retracted := func(trailing ...task.Event) []task.Event {
			events := append(recClosed("V22", checked()),
				task.Event{Task: "V22", Kind: task.Retracted, Actor: "the owner", Reason: "the parity set disagreed"},
				task.Event{Task: "V23", Kind: task.Started, Actor: "another agent"},
			)
			return append(events, trailing...)
		}

		It("reports one finding per dependent whose own work had started, naming the retraction it rests on", func() {
			findings := recOf(recReconcile(recRecords(retracted()...), lk), task.FindingDependent)
			Expect(findings).To(HaveLen(1))
			Expect(findings[0].Task).To(Equal("V23"))
			Expect(findings[0].Msg).To(ContainSubstring("V22"))
			Expect(findings[0].Level()).To(Equal(task.SeverityWarn))
		})

		It("reports nothing once the task has been accepted again", func() {
			again := task.Event{
				Task: "V22", Kind: task.Closed, Actor: "the owner",
				CriteriaPin: task.CriteriaPin("V22", checked()),
			}
			Expect(recOf(recReconcile(recRecords(retracted(again)...), lk), task.FindingDependent)).To(BeEmpty())
		})

		// The removal takes the edge away and the restore brings the task back
		// with nobody having judged it again, so an edge declared once more
		// meets the same withdrawn judgment.
		It("goes on reporting it when the task has been removed and restored since", func() {
			back := retracted(
				task.UndependEvent("V23", []string{"V22"}, "the owner", ""),
				task.Event{Task: "V22", Kind: task.Stopped, Actor: "the owner", Reason: "the plan changed"},
				removed("V22", "the plan changed"), restored("V22"),
				task.DependEvent("V23", []string{"V22"}, "the owner", ""),
			)
			Expect(recOne(recReconcile(recRecords(back...), lk), task.FindingDependent).Task).To(Equal("V23"))
		})

		It("reports nothing about a claim given up, which no dependent was released by", func() {
			events := []task.Event{
				{Task: "V22", Kind: task.Started, Actor: "an agent"},
				{Task: "V22", Kind: task.Stopped, Actor: "the owner", Reason: "the agent died"},
				{Task: "V23", Kind: task.Started, Actor: "another agent"},
			}
			Expect(recOf(recReconcile(recRecords(events...), lk), task.FindingDependent)).To(BeEmpty())
		})
	})

	Describe("two tasks that conflict", func() {
		var (
			start = func(id, actor string) task.Event { return task.Event{Task: id, Kind: task.Started, Actor: actor} }
			ends  = func(id string, kind task.EventKind) task.Event {
				return task.Event{Task: id, Kind: kind, Actor: "the owner", Reason: "r"}
			}
			over = func(id, name string) task.Event {
				return task.Event{Task: id, Kind: task.Forced, Actor: "the owner", Overrides: name, Reason: "r"}
			}
			// What the retraction of an acceptance leaves: V22 back in progress
			// beside V23, which was started once V22 was accepted.
			withdrawn = func(more ...task.Event) []task.Event {
				return append([]task.Event{
					conflicted("V23", "V22"), start("V22", "dana"), ends("V22", task.Closed), start("V23", "sam"), ends("V22", task.Retracted),
				}, more...)
			}
		)

		overlaps := func(events ...task.Event) []task.Finding {
			return recOf(recReconcile(recRecords(events...), lk), task.FindingOverlap)
		}

		It("are reported once while they are in progress together with no override covering it", func() {
			found := overlaps(withdrawn()...)
			Expect(found).To(HaveLen(1))
			Expect(found[0].Task).To(Equal("V22"))
			Expect(found[0].Msg).To(Equal(
				"V22 and V23 conflict and are in progress together, under dana and sam, and no override covers it"))
			Expect(found[0].Level()).To(Equal(task.SeverityWarn))
		})

		DescribeTable("are reported for as long as that lasts",
			func(reported bool, more ...task.Event) {
				found := overlaps(withdrawn(more...)...)
				if reported {
					Expect(found).To(HaveLen(1))
				} else {
					Expect(found).To(BeEmpty())
				}
			},
			Entry("with a result recorded since", true, ends("V23", task.Recorded)),
			Entry("until one is given back", false, ends("V23", task.Stopped)),
			Entry("until the other is accepted again", false, ends("V22", task.Closed)),
			Entry("until the work of one merges", false, ends("V23", task.Shipped)),
			Entry("until the conflict is dropped", false, unconflicted("V22", "V23")),
			Entry("until somebody takes one up over the other", false,
				over("V22", "claimed:dana"), over("V22", "conflict:V23"), start("V22", "robin")),
			Entry("not by an override of the claim alone", true, over("V22", "claimed:dana"), start("V22", "robin")),
			Entry("nor by one of a late dependency between them", true,
				over("V23", "violated:V22"), task.DependEvent("V23", []string{"V22"}, "the owner", "")),
		)

		DescribeTable("are not where somebody forced it, and are again once that overlap is over",
			func(reported bool, events ...task.Event) {
				found := overlaps(append([]task.Event{start("V22", "dana")}, events...)...)
				if reported {
					Expect(found).To(HaveLen(1))
				} else {
					Expect(found).To(BeEmpty())
				}
			},
			Entry("a forced start", false, conflicted("V22", "V23"), over("V23", "conflict:V22"), start("V23", "sam")),
			Entry("a forced start, the override spelled otherwise", false,
				conflicted("V22", "V23"), over("V23", "conflict:v22"), start("V23", "sam")),
			Entry("a conflict forced between the two", false,
				start("V23", "sam"), over("V22", "violated:V23"), conflicted("V22", "V23")),
			Entry("a retraction of the one forced past", true,
				conflicted("V22", "V23"), over("V23", "conflict:V22"), start("V23", "sam"), ends("V22", task.Closed), ends("V22", task.Retracted)),
			Entry("a retraction of the one that was forced", true,
				conflicted("V22", "V23"), over("V23", "conflict:V22"), start("V23", "sam"), ends("V23", task.Closed), ends("V23", task.Retracted)),
			Entry("merged work taken up again by whoever forced its first start", true,
				conflicted("V22", "V23"), over("V23", "conflict:V22"), start("V23", "sam"), ends("V23", task.Shipped), start("V23", "sam")),
			Entry("merged work taken up over a dependency on the other", true,
				conflicted("V22", "V23"), ends("V23", task.Shipped), over("V23", "blocked:V22"), start("V23", "sam")),
			Entry("merged work taken up beside the other", true,
				conflicted("V22", "V23"), ends("V22", task.Shipped), start("V23", "sam"), start("V22", "dana")),
		)
	})

	It("is an error, and no findings, when the lookup cannot answer", func() {
		lk.err = errors.New("the forge said no")
		findings, err := task.Reconcile(recRecords(recClosed("V22", checked())...), lk)
		Expect(err).To(HaveOccurred())
		Expect(findings).To(BeEmpty())
	})

	It("reports the same findings in the same order however often it runs", func() {
		delete(lk.byTask, "V22")
		lk.misnamed = []task.Misnamed{{PR: recPR(800), Named: []string{"V99"}}, {PR: recPR(799), Named: []string{"F41x"}}}
		r := recRecords(append(recClosed("V22", checked()),
			task.Event{Task: "S13", Kind: task.Shipped, Actor: task.SyncActor, Reason: recPR(671).String() + " merged"},
		)...)

		first := recReconcile(r, lk)
		Expect(first).NotTo(BeEmpty())
		Expect(recReconcile(r, recQuietLike(lk))).To(Equal(first))
	})
})

// recQuietLike is a second lookup seeded exactly as another one was, so that
// a spec about two runs is not reading the first run's recorded questions.
func recQuietLike(lk *recLookup) *recLookup {
	return &recLookup{byTask: lk.byTask, misnamed: lk.misnamed}
}
