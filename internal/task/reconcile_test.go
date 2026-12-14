package task_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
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
// specs' adoption boundary, carrying no body and the answer a lookup has to
// give instead: nobody has edited this body, so whatever trailer the lookup
// read is the one the merge carried.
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
//
// It is written by hand rather than generated: this task creates two files,
// and what the specs need of a lookup is a seeded answer and an error, not a
// record of call arguments (plan.md, Task 10, "PRLookup is an interface").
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
// specs' definitions declare and no misnaming body, so that a spec asserting a
// finding is the only thing that produces one.
func recQuiet() *recLookup {
	return &recLookup{byTask: map[string][]task.PR{
		"V22": {recPR(669)},
		"V23": {recPR(670)},
		"S13": {recPR(671)},
	}}
}

// recDefs is the definitions every reconciliation spec reads: three tasks in
// one unit, V23 waiting on V22, and each heading present in the plans.
func recDefs() map[string]task.Def {
	return map[string]task.Def{
		"V22": {
			ID: "V22", Title: "the versioned write path", Unit: "V",
			Heading: "Task V22: the versioned write path", Criteria: checked(),
		},
		"V23": {
			ID: "V23", Title: "the versioned read path", Unit: "V",
			Heading:  "Task V23: the versioned read path",
			Criteria: checked(),
			Blockers: []task.Blocker{{Task: "V22", On: task.OpClaim, Rel: task.ReleaseDone}},
		},
		"S13": {
			ID: "S13", Title: "copy the keys", Unit: "S",
			Heading: "Task S13: copy the keys", Criteria: checked(),
		},
	}
}

// recHeadings is the heading scan that agrees with the definitions: one
// heading per definition. A spec that wants a disagreement writes it.
func recHeadings(defs map[string]task.Def) []task.Heading {
	out := make([]task.Heading, 0, len(defs))
	for _, id := range slices.Sorted(maps.Keys(defs)) {
		out = append(out, task.Heading{
			ID:   id,
			Text: defs[id].Heading,
			Loc:  "docs/plans/" + defs[id].Unit + ".md:1",
		})
	}
	return out
}

// recRecords is the records of a board that reconciles clean, with the events
// given folded into it.
func recRecords(defs map[string]task.Def, events []task.Event) task.Records {
	g, _ := graphOf(defs)
	return task.Records{Defs: defs, Headings: recHeadings(defs), Events: events, Graph: g}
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

// recClosed is the events of a task accepted against the criteria given: a
// registration, a claim, a merge and the close that pins them.
func recClosed(id string, criteria []task.Criterion) []task.Event {
	return []task.Event{
		{Task: id, Kind: task.Registered, Actor: "the owner"},
		{Task: id, Kind: task.Claimed, Actor: "an agent"},
		{Task: id, Kind: task.Shipped, Actor: "pitmaster sync", Reason: recPR(669).String() + " merged"},
		{Task: id, Kind: task.Done, Actor: "an agent", DefHash: task.CriteriaPin(id, criteria)},
	}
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

	It("reads none with its category", func() {
		tasks, none, err := task.ParseTrailer("Task: none (plan)\n")
		Expect(err).NotTo(HaveOccurred())
		Expect(tasks).To(BeEmpty())
		Expect(none).To(Equal([]string{"plan"}))
	})

	It("refuses a bare none, because the category is what keeps none from being the one-call fix", func() {
		_, _, err := task.ParseTrailer("Task: none\n")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("category"))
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
			{Kind: task.FindingUntracked, Severity: task.SeverityError},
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

	It("is 0 over a load's own findings, which are a worklist and do not fail a reconciliation on their own", func() {
		load := []task.Finding{
			{Kind: task.FindingFlagged, Task: "V22", Msg: "a human has to read this line"},
			{Kind: task.FindingUnparsed, Task: "V23"},
			{Kind: task.FindingCycle, Task: "BC-26"},
		}
		for _, f := range load {
			Expect(f.Level()).To(Equal(task.SeverityWarn), "the severity of %s", f.Kind)
		}
		Expect(task.ExitCode(load)).To(Equal(0))
	})

	It("is 1 for a prerequisite no definition declares, which is an error and not a worklist entry", func() {
		// The owner's ruling of 2026-12-14: a dependency must name a task that
		// is defined, and anything else is an error. It was a warning, and a
		// BC-99 typed for BC-9 was accepted in silence behind an edge that can
		// never open.
		f := task.Finding{
			Kind: task.FindingUnknown, Task: "V22", Loc: "plans/V.md:7",
			Msg: "the prerequisite BC-99 names a task no definition declares",
		}
		Expect(f.Severity).To(Equal(task.SeverityUnset))
		Expect(f.Level()).To(Equal(task.SeverityError))
		Expect(task.ExitCode([]task.Finding{f})).To(Equal(1))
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
		recAppend(l, recClosed("V22", checked())...)
		Expect(stateOf(l, "V22").Status).To(Equal(task.StatusDone))
		lk.byTask["V22"] = []task.PR{recPR(669), recPR(702)}

		appended, err := task.Sync(l, lk, recSince)
		Expect(err).NotTo(HaveOccurred())
		Expect(appended).To(HaveLen(1))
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
		findings := recReconcile(recRecords(recDefs(), recClosed("V22", checked())), lk)
		Expect(findings).To(BeEmpty())
		Expect(task.ExitCode(findings)).To(Equal(0))
	})

	Describe("a trailer naming a task on no board", func() {
		It("reports it at error severity, because the body asserts a task the board says does not exist", func() {
			lk.misnamed = []task.Misnamed{
				{PR: recPR(800), Named: []string{"V99"}},
				{PR: recPR(799), Named: []string{"F41x"}},
			}
			findings := recReconcile(recRecords(recDefs(), nil), lk)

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
			f := recOne(recReconcile(recRecords(recDefs(), nil), lk), task.FindingAbsent)
			Expect(f.Msg).To(ContainSubstring("F41x"))
		})

		It("names the repository a pull request merged in, so three repositories' numbers cannot be confused", func() {
			lk.misnamed = []task.Misnamed{
				{PR: task.PR{Owner: recOwner, Repo: recThere, Number: 669, MergedAt: recMerged}, Named: []string{"V99"}},
			}
			Expect(recOne(recReconcile(recRecords(recDefs(), nil), lk), task.FindingAbsent).Loc).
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
			findings := recReconcile(recRecords(recDefs(), nil), lk)
			Expect(findings).To(BeEmpty())
			Expect(task.ExitCode(findings)).To(Equal(0))
		})

		It("has no finding kind left to report it under", func() {
			// The kinds a reconciliation can produce, so that reinstating the
			// demand takes adding one back rather than setting a severity.
			for _, kind := range []task.FindingKind{
				task.FindingUnaccepted, task.FindingStale, task.FindingUntracked,
				task.FindingDrift, task.FindingForced, task.FindingDependent,
				task.FindingVacuous, task.FindingAbsent,
			} {
				Expect(string(kind)).NotTo(Equal("unattributed"))
				Expect(string(kind)).NotTo(Equal("nontask"))
			}
		})
	})

	Describe("vacuity", func() {
		It("reports it, at error severity, when it loaded no definitions, because finding nothing to check is not finding nothing wrong", func() {
			defs := recDefs()
			r := recRecords(defs, nil)
			r.Defs = nil
			lk.misnamed = []task.Misnamed{{PR: recPR(800), Named: []string{"V99"}}}

			findings := recReconcile(r, lk)
			Expect(recKinds(findings)).To(Equal([]task.FindingKind{task.FindingVacuous}))
			Expect(findings[0].Msg).To(ContainSubstring("definition"))
			Expect(task.ExitCode(findings)).To(Equal(1))
		})

		It("reports it when it loaded no headings at all", func() {
			r := recRecords(recDefs(), nil)
			r.Headings = nil
			findings := recReconcile(r, lk)
			Expect(recKinds(findings)).To(Equal([]task.FindingKind{task.FindingVacuous}))
			Expect(findings[0].Msg).To(ContainSubstring("heading"))
		})

		It("asks the forge nothing and reports nothing else, so the one thing it has to say is not buried", func() {
			r := recRecords(recDefs(), nil)
			r.Defs = nil
			lk.misnamed = []task.Misnamed{{PR: recPR(800), Named: []string{"V99"}}}

			Expect(recReconcile(r, lk)).To(HaveLen(1))
			Expect(lk.unknown).To(Equal(0))
			Expect(lk.asked).To(BeEmpty())
		})
	})

	Describe("work that merged and was never accepted", func() {
		It("reports a shipped task nobody closed, naming the pull requests the log itself records", func() {
			events := []task.Event{
				{Task: "V22", Kind: task.Registered, Actor: "the owner"},
				{Task: "V22", Kind: task.Claimed, Actor: "an agent"},
				{Task: "V22", Kind: task.Shipped, Actor: task.SyncActor, Reason: recPR(669).String() + " merged"},
			}
			findings := recReconcile(recRecords(recDefs(), events), lk)

			f := recOne(findings, task.FindingUnaccepted)
			Expect(f.Task).To(Equal("V22"))
			Expect(f.Msg).To(ContainSubstring("jhoblitt/rgw-go#669"))
			Expect(lk.asked).To(BeEmpty(), "the merged pull requests are in the log already")
		})

		It("keeps it below error severity, so a board with work awaiting acceptance is not red on the day it lands", func() {
			events := []task.Event{
				{Task: "V22", Kind: task.Registered, Actor: "the owner"},
				{Task: "V22", Kind: task.Shipped, Actor: task.SyncActor, Reason: recPR(669).String() + " merged"},
			}
			findings := recReconcile(recRecords(recDefs(), events), lk)
			Expect(recOne(findings, task.FindingUnaccepted).Level()).To(Equal(task.SeverityWarn))
			Expect(task.ExitCode(findings)).To(Equal(0))
		})
	})

	Describe("a task completed with no pull request at all", func() {
		// The owner's second ruling of 2026-12-14. Reconfiguring a repository's
		// settings and changing a kernel's command line are real work that
		// merges nothing, and the close gate has never asked for a merge
		// (gate.go, CloseRefusals), so nothing here may ask for one either.
		It("is not a finding, and the forge is not asked about it", func() {
			delete(lk.byTask, "V22")
			findings := recReconcile(recRecords(recDefs(), recClosed("V22", checked())), lk)

			Expect(findings).To(BeEmpty())
			Expect(task.ExitCode(findings)).To(Equal(0))
			Expect(lk.asked).NotTo(ContainElement("V22"),
				"the forge has nothing to say about a task that merged nothing")
		})

		It("is not a finding for a task the migration closed by hand either, and needs no exemption to say so", func() {
			// 195 of the first consumer's tasks are these, and each of them used
			// to cost a note saying the check was not checking something.
			events := []task.Event{{Task: "V22", Kind: task.ClosedAtAdoption, Actor: "the migration"}}
			findings := recReconcile(recRecords(recDefs(), events), lk)

			Expect(findings).To(BeEmpty())
			Expect(task.ExitCode(findings)).To(Equal(0))
		})
	})

	Describe("the definitions against the plans", func() {
		It("reports a definition claiming a heading the plans no longer hold, naming both", func() {
			defs := recDefs()
			r := recRecords(defs, nil)
			r.Headings = recHeadings(map[string]task.Def{"V23": defs["V23"], "S13": defs["S13"]})

			f := recOne(recReconcile(r, lk), task.FindingStale)
			Expect(f.Task).To(Equal("V22"))
			Expect(f.Msg).To(ContainSubstring("Task V22: the versioned write path"))
			Expect(f.Level()).To(Equal(task.SeverityWarn))
		})

		It("reports nothing about a definition that claims no heading, because a task may exist with no plan heading", func() {
			defs := recDefs()
			bare := defs["V22"]
			bare.Heading = ""
			defs["V22"] = bare
			r := recRecords(defs, nil)
			r.Headings = recHeadings(map[string]task.Def{"V23": defs["V23"], "S13": defs["S13"]})

			Expect(recReconcile(r, lk)).To(BeEmpty())
		})

		It("reports a heading no definition declares, at error severity, naming where to look", func() {
			r := recRecords(recDefs(), nil)
			r.Headings = append(r.Headings, task.Heading{
				ID: "V24", Text: "Task V24: the next one", Loc: "docs/plans/V.md:40",
			})

			f := recOne(recReconcile(r, lk), task.FindingUntracked)
			Expect(f.Task).To(Equal("V24"))
			Expect(f.Loc).To(Equal("docs/plans/V.md:40"))
			Expect(f.Level()).To(Equal(task.SeverityError))
		})

		It("reports a reworded heading once, as the definition's stale claim", func() {
			defs := recDefs()
			r := recRecords(defs, nil)
			for i := range r.Headings {
				if r.Headings[i].ID == "V22" {
					r.Headings[i].Text = "Task V22: the versioned write path, rewritten"
				}
			}

			Expect(recKinds(recReconcile(r, lk))).To(Equal([]task.FindingKind{task.FindingStale}))
		})
	})

	Describe("a judgment and the definition it was made against", func() {
		It("reports a closed task whose criteria changed after the close", func() {
			defs := recDefs()
			moved := defs["V22"]
			moved.Criteria = judged()
			defs["V22"] = moved

			f := recOne(recReconcile(recRecords(defs, recClosed("V22", checked())), lk), task.FindingDrift)
			Expect(f.Task).To(Equal("V22"))
			Expect(f.Level()).To(Equal(task.SeverityWarn))
		})

		It("reports nothing where the close pinned the criteria that now stand", func() {
			Expect(recReconcile(recRecords(recDefs(), recClosed("V22", checked())), lk)).To(BeEmpty())
		})

		It("reports nothing about an adoption close, which pinned nothing to compare", func() {
			events := []task.Event{{Task: "V22", Kind: task.ClosedAtAdoption, Actor: "the migration"}}
			Expect(recOf(recReconcile(recRecords(recDefs(), events), lk), task.FindingDrift)).To(BeEmpty())
		})
	})

	Describe("an override that has not lapsed", func() {
		// A definition with no criteria is what the claim gate raises
		// claim:criteria over, which is the refusal these forces name.
		criteriaLess := func() map[string]task.Def {
			defs := recDefs()
			bare := defs["V22"]
			bare.Criteria = nil
			defs["V22"] = bare
			return defs
		}
		forced := func() []task.Event {
			return []task.Event{
				{Task: "V22", Kind: task.Registered, Actor: "the owner"},
				{
					Task: "V22", Kind: task.Forced, Actor: "the owner",
					Overrides: "claim:criteria", Reason: "the obligations land in the task's own pull request",
				},
			}
		}

		It("reports it, carrying the reason the force recorded", func() {
			f := recOne(recReconcile(recRecords(criteriaLess(), forced()), lk), task.FindingForced)
			Expect(f.Task).To(Equal("V22"))
			Expect(f.Msg).To(ContainSubstring("claim:criteria"))
			Expect(f.Msg).To(ContainSubstring("the obligations land in the task's own pull request"))
			Expect(f.Level()).To(Equal(task.SeverityWarn))
		})

		It("goes quiet once the refusal it named stops holding, with nobody acknowledging anything", func() {
			Expect(recOf(recReconcile(recRecords(recDefs(), forced()), lk), task.FindingForced)).To(BeEmpty())
		})
	})

	Describe("a withdrawn judgment", func() {
		retracted := func(trailing ...task.Event) []task.Event {
			events := []task.Event{
				{Task: "V22", Kind: task.Registered, Actor: "the owner"},
				{Task: "V22", Kind: task.Claimed, Actor: "an agent"},
				{Task: "V22", Kind: task.Shipped, Actor: task.SyncActor, Reason: recPR(669).String() + " merged"},
				{Task: "V22", Kind: task.Done, Actor: "an agent", DefHash: task.CriteriaPin("V22", checked())},
				{Task: "V22", Kind: task.Retracted, Actor: "the owner", Reason: "the parity set disagreed"},
				{Task: "V23", Kind: task.Registered, Actor: "the owner"},
				{Task: "V23", Kind: task.Claimed, Actor: "another agent"},
			}
			return append(events, trailing...)
		}

		It("reports one finding per dependent whose own work had started, naming the retraction it rests on", func() {
			findings := recOf(recReconcile(recRecords(recDefs(), retracted()), lk), task.FindingDependent)
			Expect(findings).To(HaveLen(1))
			Expect(findings[0].Task).To(Equal("V23"))
			Expect(findings[0].Msg).To(ContainSubstring("V22"))
			Expect(findings[0].Level()).To(Equal(task.SeverityWarn))
		})

		It("reports nothing once the task has been accepted again", func() {
			again := task.Event{Task: "V22", Kind: task.Done, Actor: "the owner", DefHash: task.CriteriaPin("V22", checked())}
			Expect(recOf(recReconcile(recRecords(recDefs(), retracted(again)), lk), task.FindingDependent)).To(BeEmpty())
		})

		It("reports nothing about a withdrawn claim, which no dependent was released by", func() {
			events := []task.Event{
				{Task: "V22", Kind: task.Registered, Actor: "the owner"},
				{Task: "V22", Kind: task.Claimed, Actor: "an agent"},
				{Task: "V22", Kind: task.Retracted, Actor: "the owner", Reason: "the agent died"},
				{Task: "V23", Kind: task.Registered, Actor: "the owner"},
				{Task: "V23", Kind: task.Claimed, Actor: "another agent"},
			}
			Expect(recOf(recReconcile(recRecords(recDefs(), events), lk), task.FindingDependent)).To(BeEmpty())
		})
	})

	It("is an error, and no findings, when the lookup cannot answer", func() {
		lk.err = errors.New("the forge said no")
		findings, err := task.Reconcile(recRecords(recDefs(), recClosed("V22", checked())), lk)
		Expect(err).To(HaveOccurred())
		Expect(findings).To(BeEmpty())
	})

	It("reports the same findings in the same order however often it runs", func() {
		defs := recDefs()
		delete(lk.byTask, "V22")
		lk.misnamed = []task.Misnamed{{PR: recPR(800), Named: []string{"V99"}}, {PR: recPR(799), Named: []string{"F41x"}}}
		r := recRecords(defs, append(recClosed("V22", checked()), task.Event{
			Task: "S13", Kind: task.Registered, Actor: "the owner",
		}, task.Event{
			Task: "S13", Kind: task.Shipped, Actor: task.SyncActor, Reason: recPR(671).String() + " merged",
		}))
		r.Headings = append(r.Headings, task.Heading{ID: "V24", Text: "Task V24: the next one", Loc: "docs/plans/V.md:40"})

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

// recPlanRepo is a repository holding the plan files given, committed,
// because a scan reads a ref through git and never the working tree.
func recPlanRepo(files map[string]string) string {
	GinkgoHelper()
	dir := GinkgoT().TempDir()
	for name, body := range files {
		full := filepath.Join(dir, name)
		Expect(os.MkdirAll(filepath.Dir(full), 0o750)).To(Succeed())
		Expect(os.WriteFile(full, []byte(body), 0o600)).To(Succeed())
	}
	runGit(dir, "init", "-q", "-b", "main")
	runGit(dir, "add", "-A")
	runGit(dir, "commit", "-q", "-m", "the plans")
	return dir
}

// recConfig is the first consumer's conventions: plans under docs/plans, read
// by the Markdown dialect, with an id pattern that cannot spell T-gate --
// which is true of the pattern the first consumer would write and is the
// whole reason the heading scan does not use it.
func recConfig() task.Config {
	return task.Config{PlanGlobs: []string{"docs/plans/*.md"}, Grammar: dialect}
}

// recHeadingIDs is the id of every heading a scan found, in the order it
// found them.
func recHeadingIDs(headings []task.Heading) []string {
	ids := make([]string, 0, len(headings))
	for _, h := range headings {
		ids = append(ids, h.ID)
	}
	return ids
}

var _ = Describe("PlanHeadings", func() {
	It("reads a task-shaped heading whose id the configured pattern cannot spell, which the definitions skip in silence", func() {
		repo := recPlanRepo(map[string]string{"docs/plans/T-gate-tooling.md": `# Phase 2 unit T: gate tooling

### Task T-9: the harness

- **Depends on:** nothing.

### Task T-gate: the phase gate

- **Depends on:** nothing.
`})
		headings, err := task.PlanHeadings(repo, "HEAD", recConfig())
		Expect(err).NotTo(HaveOccurred())
		Expect(recHeadingIDs(headings)).To(Equal([]string{"T-9", "T-gate"}))
		Expect(headings[1].Text).To(Equal("Task T-gate: the phase gate"))
		Expect(headings[1].Loc).To(Equal("docs/plans/T-gate-tooling.md:7"))
	})

	It("reads nothing out of the prose headings a plan is mostly made of", func() {
		repo := recPlanRepo(map[string]string{"docs/plans/V-versioning.md": `# Phase 2 unit V: versioning

## Round 8: the plan after the cuts

### V: versioning

## Order

### Shared
`})
		headings, err := task.PlanHeadings(repo, "HEAD", recConfig())
		Expect(err).NotTo(HaveOccurred())
		Expect(headings).To(BeEmpty())
	})

	It("reads nothing out of a fenced block, where a plan keeps its samples", func() {
		repo := recPlanRepo(map[string]string{"docs/plans/V-versioning.md": "### Task V22: the real one\n\n```\n### Task V99: a sample\n```\n"})
		headings, err := task.PlanHeadings(repo, "HEAD", recConfig())
		Expect(err).NotTo(HaveOccurred())
		Expect(recHeadingIDs(headings)).To(Equal([]string{"V22"}))
	})

	It("reads only the files the config names", func() {
		repo := recPlanRepo(map[string]string{
			"docs/plans/V-versioning.md": "### Task V22: the real one\n",
			"docs/notes/V-draft.md":      "### Task V98: a draft nobody tracks\n",
		})
		headings, err := task.PlanHeadings(repo, "HEAD", recConfig())
		Expect(err).NotTo(HaveOccurred())
		Expect(recHeadingIDs(headings)).To(Equal([]string{"V22"}))
	})

	It("is the half a reconciliation needs to catch a task the definitions never read", func() {
		repo := recPlanRepo(map[string]string{"docs/plans/T-gate-tooling.md": `### Task T-9: the harness

- **Depends on:** nothing.

### Task T-gate: the phase gate

- **Depends on:** nothing.
`})
		cfg := recConfig()
		defs, load, err := task.LoadDefs(repo, "HEAD", cfg)
		Expect(err).NotTo(HaveOccurred())
		Expect(slices.Sorted(maps.Keys(defs))).To(Equal([]string{"T-9"}), "the pattern cannot spell T-gate")

		headings, err := task.PlanHeadings(repo, "HEAD", cfg)
		Expect(err).NotTo(HaveOccurred())
		g, _, err := task.BuildGraph(defs, load)
		Expect(err).NotTo(HaveOccurred())

		findings := recReconcile(task.Records{
			Defs: defs, Headings: headings, Graph: g,
		}, &recLookup{})
		f := recOne(findings, task.FindingUntracked)
		Expect(f.Task).To(Equal("T-gate"))
		Expect(task.ExitCode(findings)).To(Equal(1))
	})
})
