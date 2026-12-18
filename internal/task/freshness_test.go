package task_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// freshLine is the report's line under one label, as a person reads it.
func freshLine(out, label string) string {
	GinkgoHelper()
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(line, label) {
			return line
		}
	}
	Fail("the board carries no " + label + " line:\n" + out)
	return ""
}

// originText is what a person is told about origin, reached the only way there
// is: the board is where the report is printed.
func originText(f task.Freshness) string {
	GinkgoHelper()
	var out bytes.Buffer
	Expect(task.Render(&out, task.Fold(nil), task.RenderOpts{
		Output: task.OutputText, Freshness: f,
	})).To(Succeed())
	return freshLine(out.String(), "origin")
}

// These specs run against real repositories, because what is being checked is
// what git says about two refs: a fake would be a second answer to the question
// the code asks git, and the one that matters.
var _ = Describe("how fresh a copy of the board is", func() {
	var (
		repo string
		ref  string
	)

	BeforeEach(func() {
		repo = logRepo()
		ref = task.BranchRef(task.DefaultBranch)
	})

	// freshness is the report for a log, with the events it holds.
	freshness := func(l *task.Log) task.Freshness {
		GinkgoHelper()
		events, err := l.Read()
		Expect(err).NotTo(HaveOccurred())
		f, err := task.ReadFreshness(l, events)
		Expect(err).NotTo(HaveOccurred())
		return f
	}

	// appended writes one event, which is one commit of the log.
	appended := func(l *task.Log, id string, kind task.EventKind) {
		GinkgoHelper()
		Expect(l.AppendAt(l.Tip(), task.Event{Task: id, Kind: kind, Actor: "specs"})).To(Succeed())
	}

	Describe("against origin, with no network at all", func() {
		// The whole point: a lag against the tip origin holds right now would
		// take a fetch, and no verb that reads state reaches the network. So
		// the report is read from the remote-tracking ref, and the one thing it
		// must never do is pretend otherwise.
		It("asks git for no remote, so the report is readable with none in reach", func() {
			l := openLog(repo, ref)
			remote := bareRemote(repo)
			appended(l, "S1", task.Added)
			Expect(l.Push()).To(Succeed())
			// The remote is moved out from under this copy. ls-remote would now
			// fail and a fetch would too; the tracking ref is still there, and
			// it is what this copy last heard.
			Expect(os.Rename(remote, remote+".gone")).To(Succeed())

			f := freshness(l)
			Expect(f.Origin.State).To(Equal(task.OriginInStep))
			Expect(f.Origin.LastHeard).To(Equal(l.Tip()))
		})

		It("reports a repository with no origin apart from one nothing has been heard from", func() {
			l := openLog(repo, ref)
			appended(l, "S1", task.Added)

			Expect(freshness(l).Origin.State).To(Equal(task.OriginAbsent),
				"there is nothing to have heard from, which is a different fact")

			bareRemote(repo)
			Expect(freshness(l).Origin.State).To(Equal(task.OriginUnheard),
				"an origin this copy has not heard from says nothing about whether origin holds a board")
			Expect(freshness(l).Origin.LastHeard).To(BeEmpty())
		})

		It("reports a copy in step with what it last heard", func() {
			l := openLog(repo, ref)
			bareRemote(repo)
			appended(l, "S1", task.Added)
			Expect(l.Push()).To(Succeed())

			f := freshness(l)
			Expect(f.Origin.State).To(Equal(task.OriginInStep))
			Expect(f.Origin.Local).To(Equal(l.Tip()))
			Expect(f.Origin.LastHeard).To(Equal(l.Tip()))
			Expect(f.Origin.Unpublished).To(BeZero())
			Expect(f.Origin.Untaken).To(BeZero())
		})

		// Only `push` publishes, so this is the state a board written in a
		// clone sits in until somebody remembers. It is the hazard the report
		// exists for.
		It("counts the events this copy holds that the origin it last heard did not", func() {
			l := openLog(repo, ref)
			bareRemote(repo)
			appended(l, "S1", task.Added)
			Expect(l.Push()).To(Succeed())
			published := l.Tip()
			appended(l, "S1", task.Started)
			appended(l, "S1", task.Stopped)

			f := freshness(l)
			Expect(f.Origin.State).To(Equal(task.OriginAhead))
			Expect(f.Origin.Unpublished).To(Equal(2))
			Expect(f.Origin.Untaken).To(BeZero())
			Expect(f.Origin.LastHeard).To(Equal(published))
			Expect(f.Origin.Local).To(Equal(l.Tip()))
		})

		// The report and the board have to describe ONE read. Many agents
		// append to one branch -- the premise of the compare-and-swap, not a
		// corner case -- so a second resolve of the ref here would answer about
		// a tip the events beside it were not read from, and `local` would name
		// a commit the rows were not folded from.
		It("answers about the tip the read was made against, not about the branch now", func() {
			l := openLog(repo, ref)
			bareRemote(repo)
			appended(l, "S1", task.Added)
			Expect(l.Push()).To(Succeed())
			appended(l, "S1", task.Started)

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			read := l.Tip()

			// Another worker appends between the read and the report, which is
			// what two agents on one branch do all day.
			other, err := task.OpenLog(repo, ref)
			Expect(err).NotTo(HaveOccurred())
			Expect(other.AppendAt(other.Tip(), task.Event{Task: "S1", Kind: task.Stopped, Actor: "the other agent"})).To(Succeed())
			Expect(plumb(repo, "", "rev-parse", ref)).NotTo(Equal(read), "the branch moved under the read")

			f, err := task.ReadFreshness(l, events)
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Origin.Local).To(Equal(read), "local names the commit the rows were folded from")
			Expect(f.Events).To(Equal(len(events)))
			Expect(f.Origin.Unpublished).To(Equal(1),
				"the event the other agent wrote is not this read's, and counting it would make the report disagree with the board")
		})

		It("counts the events the origin it last heard held that this copy does not", func() {
			l := openLog(repo, ref)
			remote := bareRemote(repo)
			appended(l, "S1", task.Added)
			Expect(l.Push()).To(Succeed())
			appended(l, "S1", task.Started)
			Expect(l.Push()).To(Succeed())

			// The second person's copy: a clone, pulled once, then left behind
			// while this copy published two more events.
			clone := cloneOf(remote)
			_, _, err := task.PullLog(clone, ref)
			Expect(err).NotTo(HaveOccurred())
			appended(l, "S1", task.Stopped)
			Expect(l.Push()).To(Succeed())
			plumb(clone, "", "fetch", "-q", "origin")

			stale, err := task.OpenLog(clone, ref)
			Expect(err).NotTo(HaveOccurred())
			f := freshness(stale)
			Expect(f.Origin.State).To(Equal(task.OriginBehind))
			Expect(f.Origin.Untaken).To(Equal(1))
			Expect(f.Origin.Unpublished).To(BeZero())
		})

		It("reports two writers as diverged, and never as in step", func() {
			l := openLog(repo, ref)
			remote := bareRemote(repo)
			appended(l, "S1", task.Added)
			Expect(l.Push()).To(Succeed())

			clone := cloneOf(remote)
			_, _, err := task.PullLog(clone, ref)
			Expect(err).NotTo(HaveOccurred())
			theirs, err := task.OpenLog(clone, ref)
			Expect(err).NotTo(HaveOccurred())

			// Both appended against the tip they had read, which is the one
			// state nothing in this design settles.
			appended(l, "S1", task.Started)
			Expect(l.Push()).To(Succeed())
			appended(theirs, "S1", task.Stopped)
			plumb(clone, "", "fetch", "-q", "origin")

			f := freshness(theirs)
			Expect(f.Origin.State).To(Equal(task.OriginDiverged))
			Expect(f.Origin.Unpublished).To(Equal(1))
			Expect(f.Origin.Untaken).To(Equal(1))
		})

		// A second `init` in a clone forks the log, which the guide warns
		// about: the board that copy writes can never be published.
		It("reports a log forked by a second init as diverged", func() {
			l := openLog(repo, ref)
			remote := bareRemote(repo)
			appended(l, "S1", task.Added)
			Expect(l.Push()).To(Succeed())
			appended(l, "S1", task.Started)
			Expect(l.Push()).To(Succeed())

			clone := filepath.Join(GinkgoT().TempDir(), "fork")
			plumb(filepath.Dir(clone), "", "clone", "-q", remote, clone)
			plumb(clone, "", "update-ref", "-d", ref)
			forked := openLog(clone, ref)
			appended(forked, "S9", task.Added)

			Expect(freshness(forked).Origin.State).To(Equal(task.OriginDiverged))
		})

		// The state comes from merge-base and never from the counts, and this
		// is why. Two tips that share no commit at all hold none of each
		// other's history, so the count of what each holds that the other does
		// not reads exactly like a copy that is merely behind -- and calling
		// two unrelated boards one board is the answer this must never give.
		It("reports two tips sharing no commit as diverged, whatever the counts read like", func() {
			l := openLog(repo, ref)
			bareRemote(repo)
			appended(l, "S1", task.Added)
			Expect(l.Push()).To(Succeed())
			// Asked directly, because the point is the relation between two
			// refs: a tip pitmaster did not write is refused by every read, so
			// no board is folded from this one.
			plumb(repo, "", "update-ref", ref, orphanRoot(repo))

			unrelated, err := task.OpenLog(repo, ref)
			Expect(err).NotTo(HaveOccurred())
			f, err := task.ReadFreshness(unrelated, nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Origin.State).To(Equal(task.OriginDiverged))
			Expect(f.Origin.Unpublished).To(BeZero(),
				"the counts read as behind, and the two logs are unrelated")
			// The one place the root filter is observable: origin's genesis is
			// a commit this tip does not hold, and it appends no event.
			Expect(f.Origin.Untaken).To(Equal(1),
				"origin holds a genesis and one event, and a genesis is not an event")
		})

		// Two genesis commits and nothing else: each side holds a commit the
		// other does not and neither appends an event, so both counts are zero
		// on a pair of boards that can never be reconciled. "0 unpublished and
		// 0 untaken" would read as nothing to do.
		It("says two boards share no commit rather than printing a diverged count of none", func() {
			l := openLog(repo, ref)
			bareRemote(repo)
			Expect(l.Push()).To(Succeed())
			plumb(repo, "", "update-ref", ref, orphanRoot(repo))

			unrelated, err := task.OpenLog(repo, ref)
			Expect(err).NotTo(HaveOccurred())
			f, err := task.ReadFreshness(unrelated, nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Origin.State).To(Equal(task.OriginDiverged))
			Expect(f.Origin.Unpublished).To(BeZero())
			Expect(f.Origin.Untaken).To(BeZero())
			Expect(originText(f)).To(ContainSubstring("share no commit"))
			Expect(originText(f)).NotTo(ContainSubstring("0 unpublished"))
		})
	})

	// sync runs on a timer and on a merge notification, and nothing in the log
	// says when it last did. An event carries no clock, and a sync that found
	// nothing new wrote nothing at all, so the position of sync's last WRITE is
	// not the position of its last RUN. The position is what can be said.
	Describe("where sync's shipments sit in the log", func() {
		It("reports no shipment on a board nothing has shipped", func() {
			l := openLog(repo, ref)
			appended(l, "S1", task.Added)
			appended(l, "S1", task.Started)

			f := freshness(l)
			Expect(f.Events).To(Equal(2))
			Expect(f.Sync.Count).To(BeZero())
			Expect(f.Sync.LastAt).To(BeZero())
			Expect(f.Sync.Last).To(BeEmpty())
		})

		It("reports how many shipments there are and where the last one sits", func() {
			l := openLog(repo, ref)
			appended(l, "S1", task.Added)
			appended(l, "S2", task.Added)
			appended(l, "S1", task.Shipped)
			appended(l, "S2", task.Shipped)
			appended(l, "S2", task.Started)

			f := freshness(l)
			Expect(f.Events).To(Equal(5))
			Expect(f.Sync.Count).To(Equal(2))
			Expect(f.Sync.LastAt).To(Equal(4), "the fourth event of five, which is a position and not a time")
			Expect(f.Sync.Last).To(Equal("S2"))
		})

		It("counts the whole log, which is what makes a position mean anything", func() {
			l := openLog(repo, ref)
			appended(l, "S1", task.Added)
			appended(l, "S1", task.Shipped)

			f := freshness(l)
			Expect(f.Sync.LastAt).To(Equal(f.Events),
				"a shipment that is the newest event is at the end, not at nothing")
		})
	})
})
