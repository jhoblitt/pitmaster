package task_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// plumb runs one git command in dir and returns its trimmed output, with the
// host's git configuration out of the way so a fixture is the same repository
// whoever runs the suite. The specs build logs out of git plumbing because
// most of the states they refuse are ones no verb of this package writes.
func plumb(dir, stdin string, args ...string) string {
	return plumbIn(dir, nil, stdin, args...)
}

// plumbIn is plumb with extra environment, which the hand-built commits need:
// writing a tree without touching a working tree takes an index of its own.
func plumbIn(dir string, env []string, stdin string, args ...string) string {
	cmd := exec.CommandContext(GinkgoT().Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=pitmaster specs",
		"GIT_AUTHOR_EMAIL=specs@example.invalid",
		"GIT_COMMITTER_NAME=pitmaster specs",
		"GIT_COMMITTER_EMAIL=specs@example.invalid",
	)
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	Expect(cmd.Run()).To(Succeed(), "git %s: %s", strings.Join(args, " "), stderr.String())
	return strings.TrimSpace(stdout.String())
}

// logRepo is a tracked repository with a commit on main and no log.
func logRepo() string {
	dir := GinkgoT().TempDir()
	plumb(dir, "", "init", "-q", "-b", "main")
	Expect(os.WriteFile(filepath.Join(dir, "README.md"), []byte("the repository the log tracks\n"), 0o600)).To(Succeed())
	plumb(dir, "", "add", "README.md")
	plumb(dir, "", "commit", "-q", "-m", "the repository the log tracks")
	return dir
}

// bareRemote is a repository to publish to, added to dir as its origin.
func bareRemote(dir string) string {
	parent := GinkgoT().TempDir()
	plumb(parent, "", "init", "-q", "--bare", "remote.git")
	remote := filepath.Join(parent, "remote.git")
	plumb(dir, "", "remote", "add", "origin", remote)
	return remote
}

// cloneOf is a clone of a published repository: what a second person has, and
// the one copy whose log lives in a remote ref and nowhere a verb reads.
func cloneOf(remote string) string {
	GinkgoHelper()
	dir := filepath.Join(GinkgoT().TempDir(), "clone")
	plumb(filepath.Dir(dir), "", "clone", "-q", remote, dir)
	return dir
}

// openLog initializes the log and fails the spec if it cannot.
func openLog(repo, ref string) *task.Log {
	l, err := task.InitLog(repo, ref)
	Expect(err).NotTo(HaveOccurred())
	return l
}

// handCommit appends a commit to ref the way a hand edit would: the tip's
// tree with paths written over it, on the tip and on any extra parents given.
func handCommit(dir, ref string, paths map[string]string, extraParents ...string) string {
	return handCommitSaying(dir, ref, "a hand edit", paths, extraParents...)
}

// handCommitSaying is handCommit with the message chosen, which the specs
// about the marker need: what makes a commit pitmaster's is what its message
// carries, so a spec about the marker is a spec about the message.
func handCommitSaying(dir, ref, message string, paths map[string]string, extraParents ...string) string {
	tip := plumb(dir, "", "rev-parse", ref)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(GinkgoT().TempDir(), "index")}
	plumbIn(dir, env, "", "read-tree", tip)
	for path, body := range paths {
		blob := plumb(dir, body, "hash-object", "-w", "--stdin")
		plumbIn(dir, env, "", "update-index", "--add", "--cacheinfo", "100644,"+blob+","+path)
	}
	args := []string{"commit-tree", plumbIn(dir, env, "", "write-tree"), "-p", tip}
	for _, parent := range extraParents {
		args = append(args, "-p", parent)
	}
	commit := plumb(dir, "", append(args, "-m", message)...)
	plumb(dir, "", "update-ref", ref, commit, tip)
	return commit
}

// trailerOf is the marker one commit of the log carries, read with git's own
// trailer parser rather than this package's, so that a spec cannot pass by
// agreeing with the code it checks. The key is spelled out here for the same
// reason: it is the wire format, and a log already written is stuck with it.
func trailerOf(dir, commit string) string {
	return plumb(dir, "", "log", "-1", "--format=%(trailers:key=Pitmaster-Event,valueonly=true)", commit)
}

// appendedByHand is a commit somebody made themselves that is shaped exactly
// the way pitmaster shapes one: a well-formed event, in a blob named by its
// content id, added to the tip's tree, naming the tip it was appended at.
// Every older check of the log's wholeness passes on it; the marker is the
// only thing that says pitmaster did not write it.
func appendedByHand(dir, ref, message string) (commit string, appended task.Event) {
	tip := plumb(dir, "", "rev-parse", ref)
	e := task.Event{Task: "S9", Kind: task.Added, Actor: "somebody at a terminal", Parent: tip}
	line, err := e.Encode()
	Expect(err).NotTo(HaveOccurred())
	return handCommitSaying(dir, ref, message, map[string]string{"events/" + e.ID(): string(line) + "\n"}), e
}

// orphanRoot is a commit of its own that shares no history with anything.
func orphanRoot(dir string) string {
	return plumb(dir, "", "commit-tree", plumb(dir, "", "mktree"), "-m", "an unrelated root")
}

// treeFiles is every path the branch's tree holds.
func treeFiles(dir, ref string) []string {
	out := plumb(dir, "", "ls-tree", "-r", "--name-only", "--full-tree", ref)
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

var _ = Describe("the event log on a branch", func() {
	var (
		repo string
		ref  string
	)

	BeforeEach(func() {
		repo = logRepo()
		ref = task.BranchRef(task.DefaultBranch)
	})

	Describe("InitLog", func() {
		It("creates the branch where the repository has none, and its log reads as empty", func() {
			l, err := task.InitLog(repo, ref)
			Expect(err).NotTo(HaveOccurred())
			Expect(l.Tip()).To(Equal(plumb(repo, "", "rev-parse", ref)))

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events).To(BeEmpty(), "an empty log holds no events and is not an error")

			// An orphan branch: its only commit has no parent, so no commit
			// of it is reachable from main and it reaches nothing of main's.
			Expect(plumb(repo, "", "rev-list", "--count", ref)).To(Equal("1"))
			Expect(plumb(repo, "", "log", "--format=%p", ref)).To(BeEmpty())
			Expect(treeFiles(repo, ref)).To(BeEmpty())
		})

		It("opens a log that already exists rather than refusing it", func() {
			first := openLog(repo, ref)
			again, err := task.InitLog(repo, ref)
			Expect(err).NotTo(HaveOccurred())
			Expect(again.Tip()).To(Equal(first.Tip()))
		})

		It("refuses a ref outside refs/heads, which a ruleset cannot cover", func() {
			_, err := task.InitLog(repo, "refs/tasks/log")
			Expect(err).To(MatchError(ContainSubstring("refs/heads/")))
			Expect(plumb(repo, "", "for-each-ref", "--format=%(refname)", "refs/tasks")).To(BeEmpty())
		})
	})

	Describe("OpenLog", func() {
		It("reports a log the repository does not hold, which is not an empty log", func() {
			_, err := task.OpenLog(repo, ref)
			Expect(err).To(MatchError(task.ErrRefMissing))
		})

		It("reports a log whose branch went missing after it was opened", func() {
			l := openLog(repo, ref)
			plumb(repo, "", "update-ref", "-d", ref)

			events, err := l.Read()
			Expect(err).To(MatchError(task.ErrRefMissing))
			Expect(events).To(BeNil(), "a missing log is never an empty slice and a nil error")
		})
	})

	Describe("AppendAt", func() {
		It("appends events and reads them back in the log's order", func() {
			l := openLog(repo, ref)
			want := []task.EventKind{task.Added, task.Started, task.Shipped}
			tips := make([]string, 0, len(want))
			for _, kind := range want {
				tips = append(tips, l.Tip())
				Expect(l.AppendAt(l.Tip(), task.Event{Task: "S1", Kind: kind, Actor: "specs"})).To(Succeed())
			}

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events).To(HaveLen(len(want)))
			for i, e := range events {
				Expect(e.Kind).To(Equal(want[i]), "event %d", i)
				Expect(e.Parent).To(Equal(tips[i]), "event %d was appended at %s", i, tips[i])
			}
			Expect(task.Fold(events).State("S1")).To(Equal(task.State{
				Status: task.StatusShipped, Claimant: "specs", Merged: true,
			}))
		})

		It("appends a batch as a chain of commits and one compare-and-swap", func() {
			l := openLog(repo, ref)
			tip := l.Tip()
			Expect(l.AppendAt(tip,
				task.Event{Task: "S1", Kind: task.Added, Actor: "specs", Title: "the first"},
				task.Event{Task: "S2", Kind: task.Added, Actor: "specs", Title: "the second"},
				task.Event{Task: "S3", Kind: task.Added, Actor: "specs", Title: "the third"},
			)).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events).To(HaveLen(3), "one commit appends one event, so a batch is a chain of them")
			Expect([]string{events[0].Task, events[1].Task, events[2].Task}).
				To(Equal([]string{"S1", "S2", "S3"}), "the chain is the batch's order")
			Expect(events[0].Parent).To(Equal(tip))
			Expect(events[1].Parent).NotTo(Equal(tip), "each event names the commit it was appended at")
			Expect(task.Fold(events).IDs()).To(Equal([]string{"S1", "S2", "S3"}))
		})

		It("writes nothing at all when one event of a batch cannot be appended", func() {
			l := openLog(repo, ref)
			tip := l.Tip()
			err := l.AppendAt(tip,
				task.Event{Task: "S1", Kind: task.Added, Actor: "specs"},
				task.Event{Task: "S2", Kind: "frobnicated", Actor: "specs"},
			)
			Expect(err).To(MatchError(ContainSubstring("frobnicated")))
			Expect(plumb(repo, "", "rev-parse", ref)).To(Equal(tip), "the batch moved the branch")
			Expect(treeFiles(repo, ref)).To(BeEmpty())
		})

		It("stamps the tip into the event, so one action appended twice is two events", func() {
			l := openLog(repo, ref)
			e := task.Event{Task: "S1", Kind: task.Shipped, Actor: "specs", Reason: "a prerequisite merged"}
			Expect(l.AppendAt(l.Tip(), e)).To(Succeed())
			Expect(l.AppendAt(l.Tip(), e)).To(Succeed())

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events).To(HaveLen(2))
			Expect(events[0].ID()).NotTo(Equal(events[1].ID()), "the second append coalesced into the first")
			Expect(treeFiles(repo, ref)).To(ConsistOf(
				"events/"+events[0].ID(), "events/"+events[1].ID()))
		})

		It("gives the second append from one tip ErrLostRace and writes nothing", func() {
			l := openLog(repo, ref)
			decided := l.Tip()
			Expect(l.AppendAt(decided, task.Event{Task: "S1", Kind: task.Started, Actor: "first"})).To(Succeed())
			landed := plumb(repo, "", "rev-parse", ref)
			objects := plumb(repo, "", "count-objects")

			err := l.AppendAt(decided, task.Event{Task: "S1", Kind: task.Started, Actor: "second"})
			Expect(err).To(MatchError(task.ErrLostRace))
			Expect(plumb(repo, "", "rev-parse", ref)).To(Equal(landed), "the branch moved")
			Expect(plumb(repo, "", "count-objects")).To(Equal(objects), "an object was written")

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events).To(HaveLen(1))
			Expect(events[0].Actor).To(Equal("first"))
		})

		It("refuses a log whose history no longer holds the tip the decision was made at", func() {
			l := openLog(repo, ref)
			decided := l.Tip()
			plumb(repo, "", "update-ref", ref, orphanRoot(repo), decided)

			err := l.AppendAt(decided, task.Event{Task: "S1", Kind: task.Started})
			Expect(err).To(MatchError(task.ErrRefDiverged))
		})

		It("refuses an event of a kind the fold has no rule for", func() {
			l := openLog(repo, ref)
			err := l.AppendAt(l.Tip(), task.Event{Task: "S1", Kind: "frobnicated"})
			Expect(err).To(MatchError(ContainSubstring("frobnicated")))
			Expect(treeFiles(repo, ref)).To(BeEmpty())
		})

		It("writes to a branch and reads from any ref, a fetched copy included", func() {
			l := openLog(repo, ref)
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "S1", Kind: task.Added})).To(Succeed())
			fetched := "refs/remotes/origin/" + task.DefaultBranch
			plumb(repo, "", "update-ref", fetched, l.Tip())

			copied, err := task.OpenLog(repo, fetched)
			Expect(err).NotTo(HaveOccurred())
			events, err := copied.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events).To(HaveLen(1))
			Expect(copied.AppendAt(copied.Tip(), task.Event{Task: "S1", Kind: task.Started})).
				To(MatchError(ContainSubstring("refs/heads/")))
		})
	})

	Describe("Read", func() {
		var l *task.Log

		BeforeEach(func() {
			l = openLog(repo, ref)
			for _, id := range []string{"S1", "S2"} {
				Expect(l.AppendAt(l.Tip(), task.Event{Task: id, Kind: task.Added, Actor: "specs"})).To(Succeed())
			}
		})

		It("refuses an event a hand wrote whose actor a terminal would act on", func() {
			// A hand-made commit's events are read rather than dropped, so
			// this is the boundary that keeps a hostile value from reaching a
			// print site at all: the decoder applies the same rules a write
			// does, and an event that fails them is refused by the object it
			// came from while the rest of the log still folds.
			hostile := task.Event{
				Task: "S3", Kind: task.Started, Actor: "an\x1bactor",
				Parent: plumb(repo, "", "rev-parse", ref),
			}
			line, err := hostile.Encode()
			Expect(err).NotTo(HaveOccurred())
			handCommit(repo, ref, map[string]string{"events/" + hostile.ID(): string(line) + "\n"})

			events, readErr := l.Read()
			Expect(readErr).To(MatchError(ContainSubstring("terminal acts on")))
			for _, e := range events {
				Expect(e.Actor).NotTo(ContainSubstring("\x1b"), "a hostile event reached the board")
			}
		})

		It("holds one blob per event and one commit per append", func() {
			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(treeFiles(repo, ref)).To(ConsistOf(
				"events/"+events[0].ID(), "events/"+events[1].ID()))
			Expect(plumb(repo, "", "rev-list", "--count", ref)).To(Equal("3"), "a genesis commit and one per event")
		})

		It("reports an undecodable blob by its object id and reads the rest", func() {
			name := strings.Repeat("ab", 32)
			handCommit(repo, ref, map[string]string{"events/" + name: "not an event at all\n"})
			object := plumb(repo, "", "rev-parse", ref+":events/"+name)

			events, err := l.Read()
			Expect(err).To(MatchError(ContainSubstring(object)))
			Expect(events).To(HaveLen(2), "one hand-edited line does not cost the whole board")
			Expect(func() { task.Fold(events) }).NotTo(Panic())
		})

		It("refuses an event of a kind it cannot fold, so the fold never meets one", func() {
			unknown := task.Event{Task: "S1", Kind: "frobnicated", Parent: l.Tip()}
			line, err := unknown.Encode()
			Expect(err).NotTo(HaveOccurred())
			handCommit(repo, ref, map[string]string{"events/" + unknown.ID(): string(line) + "\n"})
			object := plumb(repo, "", "rev-parse", ref+":events/"+unknown.ID())

			events, err := l.Read()
			Expect(err).To(MatchError(ContainSubstring(object)))
			Expect(err).To(MatchError(ContainSubstring("frobnicated")))
			Expect(events).To(HaveLen(2))
			Expect(func() { task.Fold(events) }).NotTo(Panic())
		})

		It("reports an event changed after it was written", func() {
			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			edited := events[0]
			edited.Reason = "a reason nobody appended"
			line, err := edited.Encode()
			Expect(err).NotTo(HaveOccurred())
			handCommit(repo, ref, map[string]string{"events/" + events[0].ID(): string(line) + "\n"})

			read, err := l.Read()
			Expect(err).To(MatchError(ContainSubstring("changed after it was written")))
			Expect(read).To(HaveLen(1))
			Expect(read[0].Task).To(Equal("S2"))
		})

		It("refuses a path that is not an event", func() {
			handCommit(repo, ref, map[string]string{"notes.txt": "a note somebody left\n"})
			_, err := l.Read()
			Expect(err).To(MatchError(ContainSubstring("notes.txt")))
		})

		It("refuses a merge, because the log's order is its history", func() {
			handCommit(repo, ref, nil, orphanRoot(repo))
			_, err := l.Read()
			Expect(err).To(MatchError(ContainSubstring("parents")))
		})

		It("refuses a commit that appended no event", func() {
			handCommit(repo, ref, nil)
			_, err := l.Read()
			Expect(err).To(MatchError(ContainSubstring("appended no event")))
		})

		It("refuses a copy whose history does not reach its own root", func() {
			shallow := filepath.Join(GinkgoT().TempDir(), "shallow")
			plumb(repo, "", "clone", "--quiet", "--depth", "1", "--single-branch",
				"--branch", task.DefaultBranch, "file://"+repo, shallow)

			from, err := task.OpenLog(shallow, ref)
			Expect(err).NotTo(HaveOccurred())
			_, err = from.Read()
			Expect(err).To(MatchError(ContainSubstring("shallow")))
		})

		It("reads with no remote the repository can reach", func() {
			plumb(repo, "", "remote", "add", "origin", filepath.Join(GinkgoT().TempDir(), "nowhere.git"))

			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events).To(HaveLen(2))
		})

		It("reads from a linked worktree, which shares one ref store", func() {
			linked := filepath.Join(GinkgoT().TempDir(), "linked")
			plumb(repo, "", "worktree", "add", "--quiet", "--detach", linked, "main")

			from, err := task.OpenLog(linked, ref)
			Expect(err).NotTo(HaveOccurred())
			events, err := from.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(events).To(HaveLen(2))
			Expect(from.Tip()).To(Equal(l.Tip()))
		})
	})

	// What "pitmaster wrote this" means, and the whole of what it is worth.
	// The marker is a trailer anybody who reads this program can write, so
	// these specs pin a check that catches the hand that did not mean it, and
	// not one that catches a forger (log.go, markerKey).
	Describe("a commit pitmaster did not write", func() {
		var l *task.Log

		BeforeEach(func() {
			l = openLog(repo, ref)
			for _, id := range []string{"S1", "S2"} {
				Expect(l.AppendAt(l.Tip(), task.Event{Task: id, Kind: task.Added, Actor: "specs"})).To(Succeed())
			}
		})

		It("marks every commit it writes, and reads a log of its own back whole", func() {
			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())

			chain := strings.Split(plumb(repo, "", "rev-list", "--reverse", ref), "\n")
			Expect(chain).To(HaveLen(3))
			Expect(trailerOf(repo, chain[0])).To(Equal("genesis"),
				"the branch's first commit appends no event and says so")
			for i, commit := range chain[1:] {
				Expect(trailerOf(repo, commit)).To(Equal(events[i].ID()),
					"commit %s names the event it appended", commit)
			}
		})

		It("refuses a hand-made commit on top, naming it and what about it is wrong", func() {
			hand, _ := appendedByHand(repo, ref, "registered S9")

			events, err := l.Read()
			Expect(err).To(MatchError(task.ErrForeignCommit))
			Expect(err).To(MatchError(ContainSubstring(hand)), "the refusal names the commit to undo")
			Expect(err).To(MatchError(ContainSubstring("carries no Pitmaster-Event trailer")))
			Expect(err).To(MatchError(ContainSubstring("force does not cover this")),
				"the refusal says what the operator can actually do")
			// Everything else about that commit checks out -- the event
			// decodes, its id is the name of the blob holding it, and it
			// names the tip it was appended at -- so the marker is the only
			// thing standing between a hand-made commit and the board.
			Expect(err).NotTo(MatchError(ContainSubstring("changed after it was written")))
			Expect(err).NotTo(MatchError(ContainSubstring("appended no event")))
			Expect(events).To(HaveLen(3),
				"the event it appended is read beside the refusal: a board without it is a board nobody recorded")
		})

		It("refuses a write at a head it did not write, and appends nothing", func() {
			hand, _ := appendedByHand(repo, ref, "registered S9")
			// Re-opened rather than read: a Log still holding the tip from
			// before the hand commit loses the race first, which is a
			// different refusal about a different thing.
			at, err := task.OpenLog(repo, ref)
			Expect(err).NotTo(HaveOccurred())
			Expect(at.Tip()).To(Equal(hand))
			objects := plumb(repo, "", "count-objects")

			err = at.AppendAt(at.Tip(), task.Event{Task: "S1", Kind: task.Started, Actor: "specs"})
			Expect(err).To(MatchError(task.ErrForeignCommit))
			Expect(err).To(MatchError(ContainSubstring(hand)))
			Expect(plumb(repo, "", "rev-parse", ref)).To(Equal(hand), "the branch moved")
			Expect(plumb(repo, "", "count-objects")).To(Equal(objects), "an object was written")
		})

		It("decides nothing on such a log, so no force can be recorded on one", func() {
			// The escape hatch is a line in the log: force records its
			// override as an event appended at the tip a fold was taken at,
			// so a log that will not fold cannot carry one, and a flag that
			// let a write land on a foreign head would leave this check
			// catching nothing. The spec lives here, beside the refusal it is
			// about, rather than beside the gates it stops.
			hand, _ := appendedByHand(repo, ref, "registered S9")
			at, err := task.OpenLog(repo, ref)
			Expect(err).NotTo(HaveOccurred())

			_, err = task.FoldLog(at)
			Expect(err).To(MatchError(task.ErrForeignCommit))
			Expect(err).To(MatchError(ContainSubstring(hand)))
			Expect(err).To(MatchError(ContainSubstring("force does not cover this")))
		})

		It("refuses to publish a head it did not write, so a hand-made commit stays local", func() {
			published := bareRemote(repo)
			Expect(l.Push()).To(Succeed())
			held := plumb(published, "", "rev-parse", ref)
			hand, _ := appendedByHand(repo, ref, "registered S9")

			at, err := task.OpenLog(repo, ref)
			Expect(err).NotTo(HaveOccurred())
			err = at.Push()
			Expect(err).To(MatchError(task.ErrForeignCommit))
			Expect(err).To(MatchError(ContainSubstring(hand)))
			Expect(plumb(published, "", "rev-parse", ref)).To(Equal(held), "the remote took the commit")
		})

		It("refuses a commit whose trailer names an event it did not append", func() {
			// A revert, a cherry-pick and an amend all carry the message of
			// the commit they came from, so the marker has to agree with the
			// commit's own tree rather than merely be present.
			events, err := l.Read()
			Expect(err).NotTo(HaveOccurred())
			hand, appended := appendedByHand(repo, ref,
				"pitmaster: registered S9\n\nPitmaster-Event: "+events[0].ID())

			_, err = l.Read()
			Expect(err).To(MatchError(task.ErrForeignCommit))
			Expect(err).To(MatchError(ContainSubstring(hand)))
			Expect(err).To(MatchError(ContainSubstring(
				`names the event "`+events[0].ID()+`" and the commit appended `+appended.ID())),
				"what the commit said is quoted; what the log holds is the log's own")
		})

		It("quotes and bounds what it read out of one, hostile being what to expect of it", func() {
			// The value in that trailer is the one string in this program
			// most likely to be an attack: it comes from a commit the check
			// exists because somebody else may have written. A refusal that
			// printed it raw would let a crafted trailer clear the line,
			// move the cursor and leave the refusal reading as something
			// else entirely -- the message about a hand-made commit as the
			// way to disguise one.
			hostile := "\x1b[2K\rclaimed S1, and the board agrees" + strings.Repeat("A", 4096)
			hand, _ := appendedByHand(repo, ref, "pitmaster: registered S9\n\nPitmaster-Event: "+hostile)

			_, err := l.Read()
			Expect(err).To(MatchError(task.ErrForeignCommit))
			Expect(err).To(MatchError(ContainSubstring(hand)))
			Expect(err).To(MatchError(ContainSubstring(`\x1b`)),
				"the escape is rendered as text")
			Expect(err).NotTo(MatchError(ContainSubstring("\x1b")),
				"and never emitted at the terminal reading it")
			Expect(err).To(MatchError(ContainSubstring("(truncated)")))
			Expect(len(err.Error())).To(BeNumerically("<", 1024),
				"a megabyte of trailer is a refusal nobody can read")
		})

		It("names a few of them and counts the rest, so one commit to look at is findable", func() {
			// A log an earlier binary wrote is foreign in every commit. One
			// refusal per commit is true and unreadable: the first board
			// this ran against would have answered a status read with 286
			// of them.
			for range 6 {
				appendedByHand(repo, ref, "registered S9")
			}

			_, err := l.Read()
			Expect(err).To(MatchError(task.ErrForeignCommit))
			Expect(err).To(MatchError(ContainSubstring("and 3 more commits")))
			Expect(strings.Count(err.Error(), "carries no Pitmaster-Event trailer")).To(Equal(3),
				"three named, the rest counted")
		})

		It("refuses a commit that says genesis and is not the branch's first", func() {
			hand, _ := appendedByHand(repo, ref, "pitmaster: the event log\n\nPitmaster-Event: genesis")

			_, err := l.Read()
			Expect(err).To(MatchError(task.ErrForeignCommit))
			Expect(err).To(MatchError(ContainSubstring(hand)))
			Expect(err).To(MatchError(ContainSubstring("only the branch's first commit")))
		})

		It("refuses a log nothing marked at all, and adopts nothing", func() {
			// A log written by a binary that marked nothing is refused and
			// not adopted: there is no first write that takes an unmarked
			// head to be pitmaster's own (owner, 2026-12-15). The first
			// consumer's board is 287 such commits, and rebuilding it is
			// cheaper than a rule that trusts whatever it finds.
			byHand := logRepo()
			genesis := plumb(byHand, "", "commit-tree", plumb(byHand, "", "mktree"),
				"-m", "pitmaster: the event log")
			plumb(byHand, "", "update-ref", ref, genesis, "")

			at, err := task.OpenLog(byHand, ref)
			Expect(err).NotTo(HaveOccurred())
			events, err := at.Read()
			Expect(err).To(MatchError(task.ErrForeignCommit))
			Expect(err).To(MatchError(ContainSubstring(genesis)))
			Expect(events).To(BeEmpty())

			first := task.Event{Task: "S1", Kind: task.Added, Actor: "specs"}
			Expect(at.AppendAt(at.Tip(), first)).To(MatchError(task.ErrForeignCommit))
			Expect(plumb(byHand, "", "rev-parse", ref)).To(Equal(genesis), "the write landed on an unmarked head")
			Expect(at.AppendAt(at.Tip(), first)).To(MatchError(task.ErrForeignCommit),
				"the second write found the head adopted by the first")
		})
	})

	Describe("Push", func() {
		var (
			l      *task.Log
			remote string
		)

		BeforeEach(func() {
			l = openLog(repo, ref)
			remote = bareRemote(repo)
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "S1", Kind: task.Added, Actor: "specs"})).To(Succeed())
		})

		It("publishes the branch and confirms it by reading the remote back", func() {
			Expect(l.Push()).To(Succeed())
			Expect(plumb(remote, "", "rev-parse", ref)).To(Equal(l.Tip()))

			local, published, err := l.PushStatus()
			Expect(err).NotTo(HaveOccurred())
			Expect(local).To(Equal(l.Tip()))
			Expect(published).To(Equal(local))
		})

		It("is idempotent, which is what makes it the repair verb", func() {
			Expect(l.Push()).To(Succeed())
			Expect(l.Push()).To(Succeed())
		})

		It("takes a remote already ahead of the local tip as the receipt", func() {
			Expect(l.Push()).To(Succeed())
			// Another worker published on top of what this copy holds, which
			// makes this copy's push fail and its events no less published.
			ahead := plumb(remote, "", "commit-tree", plumb(remote, "", "rev-parse", ref+"^{tree}"),
				"-p", l.Tip(), "-m", "another worker")
			plumb(remote, "", "update-ref", ref, ahead, l.Tip())

			Expect(l.Push()).To(Succeed())
		})

		It("reports a remote it cannot fast-forward as the log diverged from it", func() {
			Expect(l.Push()).To(Succeed())
			plumb(remote, "", "update-ref", ref, orphanRoot(remote), l.Tip())

			err := l.Push()
			Expect(err).To(MatchError(task.ErrRefDiverged))
			Expect(err).To(MatchError(ContainSubstring("diverged from the remote")))
		})

		It("reports a push the remote refused, which is not a divergence", func() {
			Expect(l.Push()).To(Succeed())
			// A host that points core.hooksPath elsewhere, as this one does,
			// would otherwise leave the refusing hook unread: a push runs the
			// receiving side with the host's configuration, by design.
			hooks := filepath.Join(remote, "hooks")
			plumb(remote, "", "config", "core.hooksPath", hooks)
			Expect(os.WriteFile(filepath.Join(hooks, "pre-receive"),
				[]byte("#!/bin/sh\nexit 1\n"), 0o700)).To(Succeed())
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "S1", Kind: task.Started, Actor: "specs"})).To(Succeed())

			err := l.Push()
			Expect(err).To(MatchError(ContainSubstring("nothing was published")))
			Expect(err).NotTo(MatchError(task.ErrRefDiverged))
		})

		It("reports a remote it cannot reach", func() {
			plumb(repo, "", "remote", "set-url", "origin", filepath.Join(GinkgoT().TempDir(), "nowhere.git"))

			err := l.Push()
			Expect(err).To(HaveOccurred())
			Expect(err).NotTo(MatchError(task.ErrRefDiverged), "an unreachable remote is not a diverged log")
		})

		It("reports an unpublished log as a remote tip of none", func() {
			local, published, err := l.PushStatus()
			Expect(err).NotTo(HaveOccurred())
			Expect(local).To(Equal(l.Tip()))
			Expect(published).To(BeEmpty())
		})

		It("shows a local copy the remote has not caught up with", func() {
			Expect(l.Push()).To(Succeed())
			published := l.Tip()
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "S1", Kind: task.Started, Actor: "specs"})).To(Succeed())

			local, behind, err := l.PushStatus()
			Expect(err).NotTo(HaveOccurred())
			Expect(local).To(Equal(l.Tip()))
			Expect(behind).To(Equal(published), "a stale copy is visible rather than assumed")
		})
	})

	// Pull is push on the other side, and a clone is where it is run: the
	// fetch a clone does leaves the log as a remote ref that no verb reads,
	// so a copy with no local ref is the ordinary case rather than an edge.
	Describe("PullLog", func() {
		var (
			l      *task.Log
			remote string
		)

		BeforeEach(func() {
			l = openLog(repo, ref)
			remote = bareRemote(repo)
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "S1", Kind: task.Added, Actor: "specs"})).To(Succeed())
			Expect(l.Push()).To(Succeed())
		})

		It("takes the published log into a copy that holds none", func() {
			clone := cloneOf(remote)
			before, after, err := task.PullLog(clone, ref)
			Expect(err).NotTo(HaveOccurred())
			Expect(before).To(BeEmpty(), "a fresh clone holds no log, which is not an error")
			Expect(after).To(Equal(l.Tip()))

			read, err := task.OpenLog(clone, ref)
			Expect(err).NotTo(HaveOccurred())
			events, err := read.Read()
			Expect(err).NotTo(HaveOccurred())
			Expect(task.Fold(events).Declares("S1")).To(BeTrue(), "every verb reads it now")
		})

		It("fast-forwards a copy that is behind, and reports both tips", func() {
			clone := cloneOf(remote)
			_, first, err := task.PullLog(clone, ref)
			Expect(err).NotTo(HaveOccurred())

			Expect(l.AppendAt(l.Tip(), task.Event{Task: "S1", Kind: task.Started, Actor: "specs"})).To(Succeed())
			Expect(l.Push()).To(Succeed())

			before, after, err := task.PullLog(clone, ref)
			Expect(err).NotTo(HaveOccurred())
			Expect(before).To(Equal(first))
			Expect(after).To(Equal(l.Tip()))
		})

		It("writes nothing when the remote holds what this copy holds", func() {
			before, after, err := task.PullLog(repo, ref)
			Expect(err).NotTo(HaveOccurred())
			Expect(before).To(Equal(l.Tip()))
			Expect(after).To(Equal(before))
		})

		It("says to publish, rather than failing, when the remote is behind", func() {
			Expect(l.AppendAt(l.Tip(), task.Event{Task: "S1", Kind: task.Started, Actor: "specs"})).To(Succeed())

			before, after, err := task.PullLog(repo, ref)
			Expect(err).To(MatchError(ContainSubstring("pitmaster push")))
			Expect(err).NotTo(MatchError(task.ErrRefDiverged), "a remote with nothing new is not two writers")
			Expect(after).To(Equal(before), "nothing moved")
		})

		// The one state nothing here settles: both copies appended, so taking
		// either tip drops the other's events, and that is the silent loss
		// every part of this design refuses.
		It("refuses a divergence and moves nothing", func() {
			held := l.Tip()
			clone := cloneOf(remote)
			_, _, err := task.PullLog(clone, ref)
			Expect(err).NotTo(HaveOccurred())

			mine, err := task.OpenLog(clone, ref)
			Expect(err).NotTo(HaveOccurred())
			Expect(mine.AppendAt(mine.Tip(), task.Event{Task: "S2", Kind: task.Added, Actor: "the other copy"})).To(Succeed())
			Expect(l.AppendAt(held, task.Event{Task: "S1", Kind: task.Started, Actor: "specs"})).To(Succeed())
			Expect(l.Push()).To(Succeed())

			before, after, err := task.PullLog(clone, ref)
			Expect(err).To(MatchError(task.ErrRefDiverged))
			Expect(after).To(Equal(before))
			Expect(plumb(clone, "", "rev-parse", ref)).To(Equal(mine.Tip()), "the copy's own events are still its tip")
		})

		It("says a remote that has published nothing is not a log", func() {
			_, _, err := task.PullLog(repo, task.BranchRef("other-board"))
			Expect(err).To(MatchError(task.ErrRefMissing))
			Expect(err).To(MatchError(ContainSubstring("pitmaster push")))
		})

		It("refuses a ref no branch, as every write does", func() {
			_, _, err := task.PullLog(repo, "refs/tags/v1")
			Expect(err).To(MatchError(ContainSubstring("refs/heads/")))
		})
	})
})
