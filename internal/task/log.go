package task

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// The log lives on a branch of the tracked repository that shares no commit
// with main: an orphan branch, so it never appears in a diff or a merge, and
// a branch rather than a ref of its own outside refs/heads, because a branch
// is what a ruleset and push protection actually cover (owner, 2026-12-11;
// coverage of a refs/tasks/* ref is unverified).
//
// Each commit appends exactly one event: one blob, holding the event's
// encoded line, at events/<event id>, added to the tree its parent commit
// held. The branch's first commit holds no event, which is what makes an
// empty log a log that exists -- a different fact from a log that is absent
// -- and leaves every event naming a real commit in Parent.
//
// A read walks the commits, because the log's order is its history: not a
// commit date, which nothing here reads, for the reason Fold gives for not
// reading a timestamp. It does not find the event each commit appended by
// diffing that commit against its parent, which is the obvious way and the
// wrong one: every tree holds every event, so a diff per commit costs the
// whole tree n times over. It matches each commit against the event whose
// Parent names that commit's parent instead, which is one pass and checks the
// same thing.
//
// The compare-and-swap an append rests on takes the value the ref must still
// hold and refuses the write if it has moved. No lock file stands in for it:
// a stale lock bricks every later write, which is the failure the prior art
// removed both of its locks over.

// DefaultBranch is the branch the log lives on where nothing names another.
const DefaultBranch = "pitmaster-state"

// branchPrefix is where a ref the log can be written to lives.
const branchPrefix = "refs/heads/"

// BranchRef is the ref a branch name denotes. Every function here takes a
// full ref name, so that a read can be pointed at a fetched copy --
// refs/remotes/origin/<branch>, which is all a CI runner has -- and never
// resolves a short name whose meaning depends on what else the repository
// holds.
func BranchRef(branch string) string { return branchPrefix + branch }

// eventDir is the directory in the branch's tree that holds the events, and
// blobMode the file mode every one of them has.
const (
	eventDir = "events"
	blobMode = "100644"
	treeMode = "040000"
	idHexLen = 2 * sha256.Size // Event.ID is a hex sha-256; see event.go.
)

// remoteName is where Push publishes and PushStatus reads. The tracked
// repository has one remote; a second one is a field of Log on the day
// something needs it.
const remoteName = "origin"

// ErrLostRace reports an append whose tip is no longer the log's. Every gate
// reads the log, decides against what it read, and appends at that tip, so
// losing the race means the world changed under the decision: the answer is
// to read the log and decide again, never to retry the write.
var ErrLostRace = errors.New("the log moved after the decision was made")

// ErrRefMissing reports a log that does not exist. It is not an empty log:
// conflating the two would let a fresh clone report every task untouched.
var ErrRefMissing = errors.New("the log does not exist")

// ErrRefDiverged reports a history that does not contain the commit it was
// expected to descend from, locally or on the remote.
var ErrRefDiverged = errors.New("the log diverged")

// Log is the event log on one branch of one repository.
type Log struct {
	repo string
	ref  string

	// tip is the commit this Log last observed the branch at: the one its
	// last read was against, moved on by its own appends. A gate decides
	// against what it read and hands that tip back to AppendAt, so this is
	// the tip of a decision and not whatever the branch holds right now.
	tip string
}

// InitLog opens the log on ref, creating the branch where the repository has
// none, so that a fresh clone has somewhere to write and ErrRefMissing is a
// diagnosis rather than a dead end. It is idempotent: a log that already
// exists is opened as it stands.
func InitLog(repo, ref string) (*Log, error) {
	if err := writableRef(ref); err != nil {
		return nil, err
	}
	l, err := OpenLog(repo, ref)
	switch {
	case err == nil:
		return l, nil
	case !errors.Is(err, ErrRefMissing):
		return nil, err
	}

	tree, err := gitIn(repo, nil, "mktree")
	if err != nil {
		return nil, fmt.Errorf("creating the log's first tree: %w", err)
	}
	commit, err := git(repo, "commit-tree", trimmed(tree), "-m", genesisMessage)
	if err != nil {
		return nil, fmt.Errorf("creating the log's first commit: %w", err)
	}
	// The empty old value is the compare-and-swap for a ref that must not
	// exist yet, so two inits racing cannot both create the branch.
	if _, err := git(repo, "update-ref", ref, trimmed(commit), ""); err != nil {
		return nil, fmt.Errorf("creating %s: %w", ref, err)
	}
	return &Log{repo: repo, ref: ref, tip: trimmed(commit)}, nil
}

// genesisMessage tells whoever finds the branch what it is. The commit it
// sits on is the only one of the log that holds no event.
const genesisMessage = `pitmaster: the event log

Every later commit on this branch adds one file under events/, named by the
event's content id, and changes nothing else. Nothing merges this branch and
nothing on it is edited by hand.`

// OpenLog opens the log on ref, which is a full ref name: BranchRef builds
// the usual one. A ref the repository does not hold is ErrRefMissing.
func OpenLog(repo, ref string) (*Log, error) {
	tip, err := resolveRef(repo, ref)
	if err != nil {
		return nil, err
	}
	return &Log{repo: repo, ref: ref, tip: tip}, nil
}

// Tip is the commit this Log last observed the branch at, which is the tip a
// gate decision was made against and the one AppendAt takes back.
func (l *Log) Tip() string { return l.tip }

// Read is every event the log holds, in the log's order.
//
// A log with an object it refuses is read as far as it can be: the refusals
// come back as the error, naming each object by its id, and the events that
// are whole come back with them, because one hand-edited line must not cost
// the whole board. Everything returned is foldable -- an event of a kind the
// fold has no rule for is refused here, where it costs an error naming the
// object, rather than reaching Fold, where it would cost a panic.
func (l *Log) Read() ([]Event, error) {
	tip, err := resolveRef(l.repo, l.ref)
	if err != nil {
		return nil, err
	}
	l.tip = tip

	chain, err := logCommits(l.repo, tip)
	if err != nil {
		return nil, err
	}
	entries, err := treeEntries(l.repo, tip)
	if err != nil {
		return nil, err
	}
	oids := make([]string, 0, len(entries))
	for _, entry := range entries {
		oids = append(oids, entry.oid)
	}
	blobs, err := catBlobs(l.repo, oids)
	if err != nil {
		return nil, err
	}

	var refusals []error
	appended := make(map[string][]recorded, len(entries))
	for _, entry := range entries {
		rec, err := recordedAt(entry, blobs[entry.oid])
		if err != nil {
			refusals = append(refusals, err)
			continue
		}
		appended[rec.event.Parent] = append(appended[rec.event.Parent], rec)
	}

	// The commit chain decides the order, and every commit but the first
	// appended one event: the one naming that commit's parent as the tip it
	// was appended at.
	events := make([]Event, 0, len(chain)-1)
	for i := 1; i < len(chain); i++ {
		at := appended[chain[i-1]]
		delete(appended, chain[i-1])
		switch len(at) {
		case 1:
			events = append(events, at[0].event)
		case 0:
			refusals = append(refusals, fmt.Errorf(
				"commit %s appended no event the log holds", chain[i]))
		default:
			refusals = append(refusals, fmt.Errorf(
				"commit %s appended %d events (%s), and one commit appends one",
				chain[i], len(at), strings.Join(oidsOf(at), ", ")))
		}
	}
	for _, parent := range slices.Sorted(maps.Keys(appended)) {
		group := appended[parent]
		for i := range group {
			refusals = append(refusals, fmt.Errorf(
				"the event in object %s names %s as the tip it was appended at, and no commit of the log appended it",
				group[i].oid, parent))
		}
	}
	if len(refusals) > 0 {
		return events, fmt.Errorf("the log on %s in %s is not whole: %w",
			l.ref, l.repo, errors.Join(refusals...))
	}
	return events, nil
}

// AppendAt appends e to the log, which must still be at tip: the tip the
// caller's gate decision was made against. That is what makes the
// compare-and-swap the mutual exclusion between the agents rather than a
// patch over it, and all of the worktrees of a clone share one ref store, so
// it is mutual exclusion across every agent on the machine with no network at
// all.
//
// A log that has moved on is ErrLostRace and nothing is written, so the
// caller re-reads and decides again; a log whose history no longer contains
// tip is ErrRefDiverged. e.Parent is stamped with tip, because the two have
// to agree and only one of them is the compare-and-swap's subject.
func (l *Log) AppendAt(tip string, e Event) error {
	if err := writableRef(l.ref); err != nil {
		return err
	}
	if tip == "" {
		return errors.New("appending takes the tip the decision was made against, and none was given")
	}
	if !slices.Contains(kinds, e.Kind) {
		return fmt.Errorf("the kind %q is not one the fold has rules for, so the log will not hold it", e.Kind)
	}
	current, err := resolveRef(l.repo, l.ref)
	if err != nil {
		return err
	}
	if current != tip {
		return l.moved(tip, current)
	}

	e.Parent = tip
	line, err := e.Encode()
	if err != nil {
		return err
	}
	id := e.ID()

	// The tree is read before anything is written, so that a refusal here
	// leaves the object store as it was.
	entries, err := treeEntries(l.repo, tip)
	if err != nil {
		return err
	}
	var listing strings.Builder
	for _, entry := range entries {
		held, ok := isEvent(entry)
		if !ok {
			return fmt.Errorf("the log on %s holds %s, which is not an event, so this binary will not append to it",
				l.ref, entry.path)
		}
		if held == id {
			return fmt.Errorf("the log on %s already holds the event %s", l.ref, id)
		}
		fmt.Fprintf(&listing, "%s %s %s\t%s\n", entry.mode, entry.kind, entry.oid, held)
	}

	// A blob holds one event and a newline, so that the file reads as a line
	// of text in every tool that shows it.
	blob, err := gitIn(l.repo, append(line, '\n'), "hash-object", "-w", "--stdin")
	if err != nil {
		return fmt.Errorf("writing the event %s: %w", id, err)
	}
	fmt.Fprintf(&listing, "%s blob %s\t%s\n", blobMode, trimmed(blob), id)
	dir, err := gitIn(l.repo, []byte(listing.String()), "mktree")
	if err != nil {
		return fmt.Errorf("building the tree holding the event %s: %w", id, err)
	}
	root, err := gitIn(l.repo, []byte(fmt.Sprintf("%s tree %s\t%s\n", treeMode, trimmed(dir), eventDir)), "mktree")
	if err != nil {
		return fmt.Errorf("building the tree holding the event %s: %w", id, err)
	}
	commit, err := git(l.repo, "commit-tree", trimmed(root), "-p", tip, "-m", commitSubject(e))
	if err != nil {
		return fmt.Errorf("committing the event %s: %w", id, err)
	}
	// The compare-and-swap: git moves the ref only if it still holds tip,
	// which closes the window between the check above and this write.
	if _, err := git(l.repo, "update-ref", l.ref, trimmed(commit), tip); err != nil {
		// A ref that moved inside that window gets the same answer as one
		// that had already moved when the check above ran.
		if current, readErr := resolveRef(l.repo, l.ref); readErr == nil && current != tip {
			return l.moved(tip, current)
		}
		return fmt.Errorf("appending the event %s at %s: %w", id, tip, err)
	}
	l.tip = trimmed(commit)
	return nil
}

// commitSubject is what git log on the branch reads as. The event itself is
// the blob the commit adds, so nothing here repeats the rest of its fields.
func commitSubject(e Event) string {
	subject := "pitmaster: " + string(e.Kind)
	if e.Task != "" {
		subject += " " + e.Task
	}
	return subject
}

// moved says which of the two things happened to a log that is no longer at
// tip: another worker appended, or the history no longer contains tip at all.
func (l *Log) moved(tip, current string) error {
	unknown, _, err := gitExpect(l.repo, 1, "rev-parse", "--verify", "--quiet", tip+"^{commit}")
	if err != nil {
		return err
	}
	if unknown {
		return fmt.Errorf("%w: the decision was made at %s, which is not a commit of %s",
			ErrRefDiverged, tip, l.repo)
	}
	descends, err := isAncestor(l.repo, tip, current)
	if err != nil {
		return err
	}
	if descends {
		return fmt.Errorf("%w: the decision was made at %s and the log is now at %s, so read it and decide again",
			ErrLostRace, tip, current)
	}
	return fmt.Errorf("%w: the log is at %s, whose history does not contain the %s the decision was made at",
		ErrRefDiverged, current, tip)
}

// Push publishes the branch to the remote, and is the last act of every verb
// that appends. A verb that meets a failure here prints it and does not run
// itself again: the append has already landed, and Parent is in the content
// hash, so a second run mints a second event rather than repeating the first.
//
// A lost response is three states and not a failure: the remote may hold the
// event, may still be at its parent, or may already be ahead because another
// worker published. So the push is fast-forward only -- no force, no leading
// plus -- and confirmed by reading the remote back. A remote that holds the
// local tip is the receipt in all three states, which is what makes calling
// this again safe. A remote that cannot be fast-forwarded is the one real
// failure, and it is ErrRefDiverged.
func (l *Log) Push() error {
	if err := writableRef(l.ref); err != nil {
		return err
	}
	local, err := resolveRef(l.repo, l.ref)
	if err != nil {
		return err
	}
	_, pushErr := gitNet(l.repo, "push", remoteName, l.ref+":"+l.ref)

	remote, err := l.remoteTip()
	if err != nil {
		return errors.Join(pushErr, err)
	}
	switch remote {
	case "":
		if pushErr != nil {
			return fmt.Errorf("publishing the log to %s: %w", remoteName, pushErr)
		}
		return fmt.Errorf("publishing the log to %s: the push reported success and the remote holds no %s",
			remoteName, l.ref)
	case local:
		return nil
	}

	// The remote is somewhere else, and answering which of the three states
	// that is takes its commits, not just its tip.
	tracking := "refs/remotes/" + remoteName + "/" + strings.TrimPrefix(l.ref, branchPrefix)
	if _, fetchErr := gitNet(l.repo, "fetch", "--quiet", remoteName, "+"+l.ref+":"+tracking); fetchErr != nil {
		return errors.Join(pushErr, fmt.Errorf("reading %s back: %w", remoteName, fetchErr))
	}
	fetched, err := resolveRef(l.repo, tracking)
	if err != nil {
		return errors.Join(pushErr, err)
	}
	holds, err := isAncestor(l.repo, local, fetched)
	if err != nil {
		return errors.Join(pushErr, err)
	}
	if holds {
		return nil
	}
	behind, err := isAncestor(l.repo, fetched, local)
	if err != nil {
		return errors.Join(pushErr, err)
	}
	if behind {
		return errors.Join(fmt.Errorf("publishing the log to %s: it is at %s, behind the local tip %s, so nothing was published",
			remoteName, fetched, local), pushErr)
	}
	return fmt.Errorf("%w from the remote: %s is at %s, which does not contain the local tip %s, so this copy cannot fast-forward it",
		ErrRefDiverged, remoteName, fetched, local)
}

// PushStatus is the log's local tip and the tip the remote holds, so that a
// stale copy is visible rather than assumed. The remote's is empty where the
// remote holds no copy at all.
//
// It asks the remote rather than reading a tracking ref, which would answer
// with whatever the last fetch happened to see -- the assumption this exists
// to replace.
func (l *Log) PushStatus() (local, remote string, err error) {
	local, err = resolveRef(l.repo, l.ref)
	if err != nil {
		return "", "", err
	}
	remote, err = l.remoteTip()
	if err != nil {
		return local, "", err
	}
	return local, remote, nil
}

// remoteTip is the commit the remote holds at the log's ref, or the empty
// string where it holds no such ref: a log that has never been published.
func (l *Log) remoteTip() (string, error) {
	out, err := gitNet(l.repo, "ls-remote", remoteName, l.ref)
	if err != nil {
		return "", fmt.Errorf("asking %s for %s: %w", remoteName, l.ref, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	switch {
	case len(lines) == 1 && lines[0] == "":
		return "", nil
	case len(lines) > 1:
		return "", fmt.Errorf("%s answered for %s with %d refs", remoteName, l.ref, len(lines))
	}
	sha, _, _ := strings.Cut(lines[0], "\t")
	return sha, nil
}

// writableRef refuses a ref the log cannot be written to. A read is pointed
// at any ref, a fetched copy on a runner included, while a write goes to a
// branch of the repository: that is what a ruleset and push protection cover.
func writableRef(ref string) error {
	if branch, ok := strings.CutPrefix(ref, branchPrefix); !ok || branch == "" {
		return fmt.Errorf("the log is written to a branch, and %q is not a ref under %s", ref, branchPrefix)
	}
	return nil
}

// resolveRef reads ref's commit.
func resolveRef(repo, ref string) (string, error) {
	missing, out, err := gitExpect(repo, 1, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	if missing || len(bytes.TrimSpace(out)) == 0 {
		return "", fmt.Errorf("%w: %s holds no %s", ErrRefMissing, repo, ref)
	}
	return trimmed(out), nil
}

// isAncestor reports whether commit a is b or an ancestor of it, which is how
// both "the log has moved on from this tip" and "the remote holds this
// commit" are asked.
func isAncestor(repo, a, b string) (bool, error) {
	no, _, err := gitExpect(repo, 1, "merge-base", "--is-ancestor", a, b)
	if err != nil {
		return false, err
	}
	return !no, nil
}

// logCommits is the branch's commits, oldest first, which is the log's order.
//
// The chain is checked as it is read. The log is a line of commits, each
// appending one event to the one before, so a merge, a second parent or a
// history that does not reach its own root is a log this binary refuses
// rather than one it reads in an order of its own choosing.
func logCommits(repo, tip string) ([]string, error) {
	out, err := git(repo, "rev-list", "--parents", "--topo-order", "--reverse", tip)
	if err != nil {
		return nil, err
	}
	var commits []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		commit, parents := fields[0], fields[1:]
		// Each case rules out the commits the next one would read a parent
		// of: the oldest commit of the log has none, and every other has one.
		switch {
		case len(commits) == 0:
			if len(parents) > 0 {
				return nil, fmt.Errorf("the log's oldest commit %s names the parent %s, which this repository does not hold, so this is a shallow or grafted copy and not the whole log",
					commit, parents[0])
			}
		case len(parents) != 1:
			return nil, fmt.Errorf("commit %s of the log has %d parents, and the log is a line of commits",
				commit, len(parents))
		case parents[0] != commits[len(commits)-1]:
			return nil, fmt.Errorf("commit %s of the log descends from %s and not from %s, so its order is not its history",
				commit, parents[0], commits[len(commits)-1])
		}
		commits = append(commits, commit)
	}
	if len(commits) == 0 {
		return nil, fmt.Errorf("%w: rev-list names no commit at %s in %s", ErrRefMissing, tip, repo)
	}
	return commits, nil
}

// treeEntry is one line of a tree listing.
type treeEntry struct {
	mode string
	kind string
	oid  string
	path string
}

// treeEntries lists every blob the commit's tree holds, with the object ids a
// refusal names.
func treeEntries(repo, commit string) ([]treeEntry, error) {
	out, err := git(repo, "ls-tree", "-r", "-z", "--full-tree", commit)
	if err != nil {
		return nil, err
	}
	var entries []treeEntry
	// ls-tree -z terminates each entry with a NUL, so the split leaves a
	// trailing empty field that is not an entry.
	for record := range strings.SplitSeq(string(out), "\x00") {
		if record == "" {
			continue
		}
		head, path, ok := strings.Cut(record, "\t")
		fields := strings.Fields(head)
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("git ls-tree in %s answered %q, which is not a tree entry", repo, record)
		}
		entries = append(entries, treeEntry{mode: fields[0], kind: fields[1], oid: fields[2], path: path})
	}
	return entries, nil
}

// catBlobs reads several objects in one git invocation, which is what keeps a
// read's cost flat in the number of commands as the log grows.
func catBlobs(repo string, oids []string) (map[string][]byte, error) {
	if len(oids) == 0 {
		return nil, nil
	}
	var request strings.Builder
	for _, oid := range oids {
		request.WriteString(oid)
		request.WriteByte('\n')
	}
	out, err := gitIn(repo, []byte(request.String()), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	// Each object answers with a header line -- the id, the type and the size
	// -- then that many bytes and a newline. The size is what makes the
	// contents, which are arbitrary bytes, safe to cut apart.
	blobs := make(map[string][]byte, len(oids))
	for rest := out; len(rest) > 0; {
		end := bytes.IndexByte(rest, '\n')
		if end < 0 {
			return nil, fmt.Errorf("git cat-file in %s ended mid-header", repo)
		}
		header := string(rest[:end])
		rest = rest[end+1:]
		fields := strings.Fields(header)
		if len(fields) != 3 {
			return nil, fmt.Errorf("git cat-file in %s answered %q", repo, header)
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size < 0 || size+1 > len(rest) {
			return nil, fmt.Errorf("git cat-file in %s answered %q and then %d bytes", repo, header, len(rest))
		}
		blobs[fields[0]] = rest[:size]
		rest = rest[size+1:]
	}
	return blobs, nil
}

// recorded is one event as the branch holds it, with the object it was read
// from, which is what a refusal names.
type recorded struct {
	event Event
	oid   string
}

// oidsOf names the objects of a group of events, for a refusal that reports
// more than one at a time.
func oidsOf(at []recorded) []string {
	oids := make([]string, 0, len(at))
	for i := range at {
		oids = append(oids, at[i].oid)
	}
	slices.Sort(oids)
	return oids
}

// recordedAt reads one entry of the branch's tree as the event it holds,
// refusing -- by object id, because that is what a reader needs in order to
// go and look -- anything the log cannot be read from.
func recordedAt(entry treeEntry, blob []byte) (recorded, error) {
	id, ok := isEvent(entry)
	if !ok {
		return recorded{}, fmt.Errorf("%s (object %s) is not an event: the log holds one blob per event, at %s/<event id>",
			entry.path, entry.oid, eventDir)
	}
	if blob == nil {
		return recorded{}, fmt.Errorf("the object %s at %s could not be read", entry.oid, entry.path)
	}
	e, err := Decode(blob)
	if err != nil {
		return recorded{}, fmt.Errorf("the event in object %s does not decode: %w", entry.oid, err)
	}
	// The fold has no rule for a kind it does not know and panics on one,
	// which is right for a defect in this package and wrong for a log a hand
	// edited: the refusal belongs here, where it is an error naming an
	// object.
	if !slices.Contains(kinds, e.Kind) {
		return recorded{}, fmt.Errorf("the event in object %s records the kind %q, which the fold has no rule for; run %q if a newer binary wrote the log",
			entry.oid, e.Kind, rebuild)
	}
	if got := e.ID(); got != id {
		return recorded{}, fmt.Errorf("the event in object %s is named %s and hashes to %s, so it was changed after it was written",
			entry.oid, id, got)
	}
	return recorded{event: e, oid: entry.oid}, nil
}

// isEvent reports the id of the event an entry holds, and whether the entry
// is one of the log's events at all.
func isEvent(entry treeEntry) (string, bool) {
	if entry.mode != blobMode || entry.kind != "blob" {
		return "", false
	}
	id, ok := strings.CutPrefix(entry.path, eventDir+"/")
	if !ok || len(id) != idHexLen {
		return "", false
	}
	for i := range len(id) {
		if c := id[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	return id, true
}

// trimmed is one object id as git prints it, with the newline off.
func trimmed(out []byte) string { return string(bytes.TrimSpace(out)) }
