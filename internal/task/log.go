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

// ErrUntaken reports a log this copy has heard origin publish and does not
// hold, which is the one place InitLog will not create one: the log it made
// would share no commit with the published one, and nothing merges two logs.
var ErrUntaken = errors.New("origin already publishes the log")

// ErrRefDiverged reports a history that does not contain the commit it was
// expected to descend from, locally or on the remote.
var ErrRefDiverged = errors.New("the log diverged")

// The marker is the whole of what "pitmaster wrote this commit" means here: a
// trailer on the commit message naming the event that commit appended, and
// the word genesis on the branch's first commit, which appends none. Every
// read checks it on every commit, and every write checks it on the head
// before it writes an object (design, "Written only by pitmaster").
//
// It is tamper-EVIDENT and not tamper-proof, and the difference is the whole
// of what it is worth. The trailer is one line of a program anybody can read:
// whoever can push to the branch can write it, and a commit carrying it
// proves nothing whatever about who made it. What it catches is the hand that
// did not mean it -- a git commit on the branch, an event file edited in a
// worktree, a revert, a cherry-pick, a squash -- caught at the next read
// instead of folded into the board as though pitmaster had recorded it. What
// it does not catch is anybody who means it: a forger copies the trailer out
// of the commit below. Nothing may be built on this as if it were proof
// (design, "It is not a security boundary": the guarantee is a record of who
// said what, never that they were entitled to say it).
//
// Signing is what would catch intent, and this design has nowhere to put a
// key: no key management, no revocation, and a branch every agent on the
// machine appends to. It was left out rather than half-built, because a check
// that reads as proof and is not is worse than no check -- somebody relies on
// it.
//
// The marker is the newest of the three things a commit of the log is checked
// for, and the weakest. An event's content id has to be the name of the blob
// that holds it, which catches an edited event; the commits have to agree
// with the tip each event records being appended at, which catches a rewrite
// (Read, and logCommits). What neither can catch, and this does, is a commit
// shaped exactly the way pitmaster shapes one.
const (
	markerKey     = "Pitmaster-Event"
	markerGenesis = "genesis"
)

// ErrForeignCommit reports a commit on the log branch that pitmaster did not
// write.
var ErrForeignCommit = errors.New("the log holds a commit pitmaster did not write")

// foreignNamed is how many commits a read names one by one before it counts
// the rest.
//
// A log nothing marked at all -- one an earlier binary wrote -- is foreign in
// every commit, and naming each would answer a board read with one line per
// commit: the first board this ran against came back with 286 of them, which
// buries the commit an operator actually has to look at. A few named and the
// rest counted is how the load reports its findings for the same reason
// (cli/session.go, reportFindings).
const foreignNamed = 3

// remedy is what an operator who meets one of these can do about it. A
// refusal that did not say would leave the one person who can repair the log
// guessing at it.
//
// No flag waives it, and --force is not one. A force waives the NAMED refusals
// a gate raised about one task and records each as an event of its own (design,
// "The escape hatch"), so a force at a foreign head would have to append to the
// very head it was excusing: it cannot so much as record itself. They are
// different kinds of no as well -- a gate's refusal lapses when the gate stops
// raising it, and a commit does not stop existing -- and a waiver that let a
// write land on a head pitmaster did not write would leave this catching
// nothing at all.
const remedy = "--force does not cover this and no flag waives it: reset the branch, and the remote's copy of it," +
	" to the last commit whose trailer is whole -- git log --format='%H %(trailers:key=" + markerKey +
	",valueonly=true)' <branch> is where to look -- and then run the verb that records what the hand-made" +
	" commit was reaching for, so that pitmaster writes it"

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
// none, so that a new board has somewhere to be written and ErrRefMissing is a
// diagnosis rather than a dead end. It is idempotent: a log that already
// exists is opened as it stands.
//
// A copy that has heard origin publish this branch is refused with ErrUntaken
// and nothing is written, since there the log exists and only the taking of it
// is missing. The question is asked of the tracking ref, so it reaches no
// network, and a board published since the last fetch is not seen.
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
	heard, err := LastHeard(repo, ref)
	if err != nil {
		return nil, err
	}
	if heard != "" {
		return nil, fmt.Errorf("%w: this copy last heard %s there at %s, and a log created here would share no commit with it:"+
			" pitmaster pull takes the published one", ErrUntaken, ref, heard)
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
// sits on is the only one of the log that holds no event, which is what its
// marker says.
const genesisMessage = `pitmaster: the event log

Every later commit on this branch adds one file under events/, named by the
event's content id, and changes nothing else. Nothing merges this branch and
nothing on it is edited by hand: pitmaster refuses to read or write a log
whose commits do not each carry the trailer below, so a commit made here by
hand stops the board rather than joining it.

` + markerKey + ": " + markerGenesis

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
//
// A commit pitmaster did not write is refused the same way, by name, and the
// event it appended still comes back with the rest. Dropping it would render
// a board nobody recorded -- an acceptance silently un-applied, a task
// reported in progress because the commit that closed it was the suspect one
// -- while rendering it beside a refusal that names the commit says both
// true things at once. What the caller does with that is the caller's: a
// report renders the board and still exits non-zero, and every decision
// refuses outright, because a gate deciding against a board somebody else
// wrote part of is the failure this check exists for (gate.go, FoldLog).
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
	blobs, err := catObjects(l.repo, oids)
	if err != nil {
		return nil, err
	}
	// The commits themselves, for the marker each one carries. Every commit
	// is checked and not the head alone: a foreign commit with pitmaster's
	// own appends on top of it would pass a check of the head, and this walk
	// is already here, so the stricter answer is the cheaper one.
	messages, err := catObjects(l.repo, chain)
	if err != nil {
		return nil, err
	}

	var refusals, unmarked []error
	foreign := false
	markers := make(map[string]string, len(chain))
	for i, commit := range chain {
		mark, carried := commitTrailer(messages[commit])
		var refusal error
		switch {
		case !carried:
			refusal = foreignf(l.ref, commit,
				"it carries no %s trailer, and every commit pitmaster writes carries one", markerKey)
		case i == 0 && mark != markerGenesis:
			refusal = foreignf(l.ref, commit,
				"it is the branch's first commit, which appends no event, and its %s trailer says %s rather than %s",
				markerKey, Shown(mark), Shown(markerGenesis))
		case i > 0 && mark == markerGenesis:
			refusal = foreignf(l.ref, commit,
				"its %s trailer says %s, which only the branch's first commit is", markerKey, Shown(markerGenesis))
		case i > 0 && !isEventID(mark):
			// Checked for shape before it is compared with an event id
			// below, because what it is compared with is the log's own
			// content and this is whatever somebody put in a message.
			refusal = foreignf(l.ref, commit,
				"its %s trailer says %s, which is not the id of an event", markerKey, Shown(mark))
		}
		if refusal != nil {
			unmarked = append(unmarked, refusal)
			foreign = true
			continue
		}
		markers[commit] = mark
	}
	if len(unmarked) > foreignNamed {
		refusals = append(refusals, unmarked[:foreignNamed]...)
		refusals = append(refusals, fmt.Errorf(
			"%w: and %d more commits of %s carry no marker this binary wrote, so this is not a log pitmaster has written at all",
			ErrForeignCommit, len(unmarked)-foreignNamed, l.ref))
	} else {
		refusals = append(refusals, unmarked...)
	}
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
			// The marker has to agree with what the commit actually
			// appended. A trailer naming an event the commit did not add is
			// a message copied onto somebody's own commit, and the one
			// naming no event at all was reported above.
			if mark, carried := markers[chain[i]]; carried && mark != at[0].event.ID() {
				refusals = append(refusals, foreignf(l.ref, chain[i],
					"its %s trailer names the event %s and the commit appended %s",
					markerKey, Shown(mark), at[0].event.ID()))
				foreign = true
			}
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
		whole := fmt.Errorf("the log on %s in %s is not whole: %w",
			l.ref, l.repo, errors.Join(refusals...))
		if foreign {
			// Said once, however many commits are foreign: it is one remedy
			// for all of them, and repeating it per commit would bury the
			// list of what to go and look at.
			return events, fmt.Errorf("%w\n%s", whole, remedy)
		}
		return events, whole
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
func (l *Log) AppendAt(tip string, events ...Event) error {
	if err := writableRef(l.ref); err != nil {
		return err
	}
	if tip == "" {
		return errors.New("appending takes the tip the decision was made against, and none was given")
	}
	if len(events) == 0 {
		return errors.New("appending takes at least one event, and none was given")
	}
	// The same rules the reader applies, applied before anything is written.
	// A write that admitted what a read refuses would make a log somebody can
	// write and nobody can read -- and nothing could repair it from inside the
	// tool, because every verb decides against a fold and the fold is the
	// thing refusing. The write is the one moment whoever typed the input can
	// still fix it (event.go, Event.validate).
	for i := range events {
		if !slices.Contains(kinds, events[i].Kind) {
			return fmt.Errorf("the kind %q is not one the fold has rules for, so the log will not hold it", events[i].Kind)
		}
		if err := events[i].validate(); err != nil {
			return err
		}
	}
	current, err := resolveRef(l.repo, l.ref)
	if err != nil {
		return err
	}
	if current != tip {
		return l.moved(tip, current)
	}
	// Every write stops here at a head pitmaster did not write, before the
	// event is encoded and long before an object is written: the log is
	// written only by pitmaster, and a write onto somebody else's commit
	// would adopt that commit into the record (design, "Written only by
	// pitmaster"). This is not a gate refusal and no force covers it; see
	// remedy.
	mark, err := headMarker(l.repo, l.ref, tip)
	if err != nil {
		return err
	}

	// The tree is read before anything is written, so that a refusal here
	// leaves the object store as it was.
	entries, err := treeEntries(l.repo, tip)
	if err != nil {
		return err
	}
	var listing strings.Builder
	marked := false
	held := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		id, ok := isEvent(entry)
		if !ok {
			return fmt.Errorf("the log on %s holds %s, which is not an event, so this binary will not append to it",
				l.ref, Shown(entry.path))
		}
		if id == mark {
			marked = true
		}
		held[id] = struct{}{}
		fmt.Fprintf(&listing, "%s %s %s\t%s\n", entry.mode, entry.kind, entry.oid, id)
	}
	// The head's marker has to agree with the head's own tree, or the trailer
	// is a line somebody copied rather than one pitmaster wrote: a revert of
	// the last append carries the reverted commit's trailer above a tree that
	// event is gone from, and a cherry-pick carries it onto a tree that never
	// held it.
	switch {
	case mark == markerGenesis && len(entries) > 0:
		return foreignf(l.ref, tip, "its %s trailer says %s, which only the branch's first commit is, and its tree already holds %d events; %s",
			markerKey, markerGenesis, len(entries), remedy)
	case mark != markerGenesis && !marked:
		return foreignf(l.ref, tip, "its %s trailer names the event %s, which the tree it holds does not; %s",
			markerKey, Shown(mark), remedy)
	}

	// One commit per event, chained, and one compare-and-swap at the end. The
	// chain is what keeps "one commit appends one event" true for a batch --
	// which is what the head marker names and what Read reads the order from
	// -- so a reader never has to decide which of several blobs a commit added
	// came first.
	parent := tip
	for i := range events {
		next, id, err := l.commitEvent(parent, &listing, held, events[i])
		if err != nil {
			return err
		}
		held[id] = struct{}{}
		parent = next
	}

	// The compare-and-swap: git moves the ref only if it still holds tip,
	// which closes the window between the check above and this write. One swap
	// for the whole batch is what makes a list of definitions land whole or
	// not at all.
	if _, err := git(l.repo, "update-ref", l.ref, parent, tip); err != nil {
		// A ref that moved inside that window gets the same answer as one
		// that had already moved when the check above ran.
		if current, readErr := resolveRef(l.repo, l.ref); readErr == nil && current != tip {
			return l.moved(tip, current)
		}
		return fmt.Errorf("appending %d events at %s: %w", len(events), tip, err)
	}
	l.tip = parent
	return nil
}

// commitEvent writes one event's blob and the commit that adds it, on top of
// parent, and reports the commit and the event's id.
//
// The listing grows as it goes, so each commit's tree holds every event the
// log has: the log is the accumulated tree, and a commit that dropped the
// events before it would be a log that lost them. Each commit carries the
// marker naming the one event it appended, which is what a read checks it
// against (headMarker).
func (l *Log) commitEvent(parent string, listing *strings.Builder, held map[string]struct{}, e Event) (commit, id string, err error) {
	e.Parent = parent
	line, err := e.Encode()
	if err != nil {
		return "", "", err
	}
	id = e.ID()
	if _, dup := held[id]; dup {
		return "", "", fmt.Errorf("the log on %s already holds the event %s", l.ref, id)
	}

	// A blob holds one event and a newline, so that the file reads as a line
	// of text in every tool that shows it.
	blob, err := gitIn(l.repo, append(line, '\n'), "hash-object", "-w", "--stdin")
	if err != nil {
		return "", "", fmt.Errorf("writing the event %s: %w", id, err)
	}
	fmt.Fprintf(listing, "%s blob %s\t%s\n", blobMode, trimmed(blob), id)
	dir, err := gitIn(l.repo, []byte(listing.String()), "mktree")
	if err != nil {
		return "", "", fmt.Errorf("building the tree holding the event %s: %w", id, err)
	}
	root, err := gitIn(l.repo, []byte(fmt.Sprintf("%s tree %s\t%s\n", treeMode, trimmed(dir), eventDir)), "mktree")
	if err != nil {
		return "", "", fmt.Errorf("building the tree holding the event %s: %w", id, err)
	}
	made, err := git(l.repo, "commit-tree", trimmed(root), "-p", parent, "-m", commitMessage(e, id))
	if err != nil {
		return "", "", fmt.Errorf("committing the event %s: %w", id, err)
	}
	return trimmed(made), id, nil
}

// commitMessage is what git log on the branch reads as: a subject, and the
// marker naming the event this commit appends. The event itself is the blob
// the commit adds, so nothing here repeats the rest of its fields.
//
// The marker goes in a paragraph of its own, which is where git's own trailer
// rule puts one and where commitTrailer looks for it.
func commitMessage(e Event, id string) string {
	subject := "pitmaster: " + string(e.Kind)
	if e.Task != "" {
		subject += " " + e.Task
	}
	return subject + "\n\n" + markerKey + ": " + id
}

// moved says which of the two things happened to a log that is no longer at
// tip: another worker appended, or the history no longer contains tip at all.
func (l *Log) moved(tip, current string) error {
	unknown, _, err := gitExpect(l.repo, "rev-parse", "--verify", "--quiet", tip+"^{commit}")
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
	// Publishing a head pitmaster did not write is how a hand-made commit
	// reaches every other copy of the board and the runner that reads it, so
	// this refuses for the reason an append does. It checks the head and not
	// the whole chain: the head is the rule the design states, a foreign
	// commit further back is what a read reports, and push is the verb an
	// operator runs to repair a log whose events have already landed, which a
	// walk of every event would turn into the verb that refuses to.
	if _, markErr := headMarker(l.repo, l.ref, local); markErr != nil {
		return markErr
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
	tracking := trackingRef(l.ref)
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

// PullLog brings the published log into this copy, fast-forward only. It is
// push's answer on the other side: a second person reads the board by taking
// what the first published.
//
// It is the one git command a reader would otherwise write by hand, and writing
// it by hand means knowing a refspec -- `origin
// refs/heads/pitmaster-state:refs/heads/pitmaster-state` -- and knowing that
// the fetch a clone does leaves the log as a remote ref no verb reads. The
// refspec is derived from the branch the verbs were already told about, so a
// board on `--branch other-board` is taken correctly by the same command, which
// is the half a documented git line cannot do.
//
// Fast-forward only, as Push is, and for a stronger reason. The log is a line
// of commits each appending one event, so a copy holding appends the remote
// does not is not behind it but divergent, and taking the remote's with a force
// would drop events this copy holds -- the silent loss the whole design
// refuses. A divergence is therefore ErrRefDiverged with nothing moved, and the
// answer is the design's everywhere: read the log and act again against what it
// says.
//
// It returns the tip this copy held before and the one it holds after, equal
// where there was nothing to take. The before is empty where this copy held no
// log at all, which is the ordinary case in a fresh clone.
//
// The objects come first and the branch moves last, and the order is not an
// implementation detail: whether the remote's tip can be taken is a question
// about history, and no local git can answer it about a commit this copy does
// not hold. So the fetch lands in the tracking ref, which is a cache of what
// the remote said and not state anybody decides from, and the branch is then
// moved by a compare-and-swap against the tip this copy held -- the same swap
// every append makes, so a pull racing an append leaves one of them unwritten
// rather than both half-written.
//
// What it does not do is read what it fetched. A head pitmaster did not write
// is refused by every verb that reads the branch, with the commit named (Read),
// and refusing it here as well would make the verb that takes a published
// repair the one verb that will not take it.
func PullLog(repo, ref string) (before, after string, err error) {
	if refErr := writableRef(ref); refErr != nil {
		return "", "", refErr
	}
	// Asked before the fetch, because "the remote has no log on this branch"
	// is a different answer from "the fetch failed", and a reader who has
	// mistyped --branch is owed the first rather than git's account of the
	// second.
	published, err := remoteRefTip(repo, ref)
	if err != nil {
		return "", "", err
	}
	if published == "" {
		return "", "", fmt.Errorf("%w on %s: %s holds no %s, so nothing has published a log there:"+
			" pitmaster push publishes one", ErrRefMissing, remoteName, remoteName, ref)
	}
	before, err = resolveRef(repo, ref)
	if err != nil && !errors.Is(err, ErrRefMissing) {
		return "", "", err
	}
	if errors.Is(err, ErrRefMissing) {
		before = ""
	}
	tracking := trackingRef(ref)
	if _, fetchErr := gitNet(repo, "fetch", "--quiet", remoteName, "+"+ref+":"+tracking); fetchErr != nil {
		return before, before, fmt.Errorf("taking %s from %s: %w", ref, remoteName, fetchErr)
	}
	fetched, err := resolveRef(repo, tracking)
	if err != nil {
		return before, before, err
	}
	if before == fetched {
		return before, before, nil
	}
	if before != "" {
		if blocked := fastForwardable(repo, before, fetched); blocked != nil {
			return before, before, blocked
		}
	}
	if _, moveErr := git(repo, "update-ref", ref, fetched, before); moveErr != nil {
		if current, readErr := resolveRef(repo, ref); readErr == nil && current != before {
			return before, current, fmt.Errorf("%w: %s moved to %s while it was being taken from %s",
				ErrLostRace, ref, current, remoteName)
		}
		return before, before, fmt.Errorf("moving %s to the %s %s holds: %w", ref, published, remoteName, moveErr)
	}
	return before, fetched, nil
}

// trackingRef is where a fetch of the log's branch lands: the remote-tracking
// ref git itself would use. It is a cache of what the remote said last, and no
// board is ever read from it -- every read is of the branch.
func trackingRef(ref string) string {
	return "refs/remotes/" + remoteName + "/" + strings.TrimPrefix(ref, branchPrefix)
}

// LastHeard is the commit this copy last heard origin hold the log's branch at,
// and empty where it has heard of none. It reads the tracking ref and reaches
// no network, so it is not what origin holds now.
func LastHeard(repo, ref string) (string, error) {
	heard, err := resolveRef(repo, trackingRef(ref))
	if errors.Is(err, ErrRefMissing) {
		return "", nil
	}
	return heard, err
}

// fastForwardable reports whether the remote's tip can be taken without losing
// what this copy holds, and says which way it is otherwise.
//
// A remote behind the local tip is not a failure to take: there is nothing
// there this copy does not have, and the answer is to publish. A remote that
// contains neither is two writers, which is the one state nothing here settles.
func fastForwardable(repo, local, remote string) error {
	ahead, err := isAncestor(repo, local, remote)
	if err != nil {
		return err
	}
	if ahead {
		return nil
	}
	behind, err := isAncestor(repo, remote, local)
	if err != nil {
		return err
	}
	if behind {
		return fmt.Errorf("%s is at %s, which this copy's %s already contains, so there is nothing to take:"+
			" pitmaster push publishes what this copy holds", remoteName, remote, local)
	}
	return fmt.Errorf("%w: %s is at %s and this copy is at %s, and neither contains the other:"+
		" both hold events the other does not, and taking either would drop the other's",
		ErrRefDiverged, remoteName, remote, local)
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
func (l *Log) remoteTip() (string, error) { return remoteRefTip(l.repo, l.ref) }

// remoteRefTip is remoteTip over a repository and a ref rather than an open
// log, because PullLog runs where there is no local ref to open: a fresh clone
// holds the log as a remote ref and nothing else, which is the case pull is for.
func remoteRefTip(repo, ref string) (string, error) {
	out, err := gitNet(repo, "ls-remote", remoteName, ref)
	if err != nil {
		return "", fmt.Errorf("asking %s for %s: %w", remoteName, ref, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	switch {
	case len(lines) == 1 && lines[0] == "":
		return "", nil
	case len(lines) > 1:
		return "", fmt.Errorf("%s answered for %s with %d refs", remoteName, ref, len(lines))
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
	missing, out, err := gitExpect(repo, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	if missing || len(bytes.TrimSpace(out)) == 0 {
		return "", fmt.Errorf("%w: %s holds no %s", ErrRefMissing, repo, ref)
	}
	return trimmed(out), nil
}

// holdsTree reports whether the repository holds the tree a result names, so
// that "the tests passed" has a referent somebody can check out and re-run
// (design, "What a close records").
//
// It is a method on the log because the log is what carries the repository: a
// gate decides against a fold and appends at a tip, and the repository the
// result is checked against is the same one the event is written to. Nothing
// else in this package needs to ask.
//
// `^{tree}` peels, so a commit's id answers for the tree that commit holds.
// That is deliberate: it is the id a person has to hand after a run, and what
// the question asks is whether this repository can produce the tree.
//
// rev-parse, not `cat-file -e`: measured on git 2.56.1, `cat-file -e
// <id>^{tree}` exits 128 for an object the repository does not hold, which is
// the exit a repository it cannot read makes as well -- so the two answers
// pitmaster's exit codes most need apart would arrive as one. `rev-parse
// --verify --quiet` exits 1 for an id that does not resolve, a blob, or
// anything else that is not a tree, and keeps 128 for the repository itself
// (exit.go, ExitRefused against ExitError).
func (l *Log) holdsTree(tree string) (bool, error) {
	// The spelling is refused here as well as by the writer's validation,
	// because this is the function that hands the value to git: a tree is hex
	// by construction or no question is asked at all, which is what keeps a
	// value out of git's option parsing (def.go, ValidTree).
	if err := ValidTree(tree); err != nil {
		return false, err
	}
	missing, out, err := gitExpect(l.repo, "rev-parse", "--verify", "--quiet", tree+"^{tree}")
	if err != nil {
		// git's own message carries the argument, which is this tree -- and it
		// is hex by construction, so the one value from outside this process
		// in it prints as it stands (status.go, THE RULE).
		return false, fmt.Errorf("asking whether %s holds a tree: %w", l.repo, err)
	}
	return !missing && len(bytes.TrimSpace(out)) > 0, nil
}

// isAncestor reports whether commit a is b or an ancestor of it, which is how
// both "the log has moved on from this tip" and "the remote holds this
// commit" are asked.
func isAncestor(repo, a, b string) (bool, error) {
	no, _, err := gitExpect(repo, "merge-base", "--is-ancestor", a, b)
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

// catObjects reads several objects in one git invocation, which is what keeps
// a read's cost flat in the number of commands as the log grows. A read takes
// two: the events' blobs, and the commits that appended them.
func catObjects(repo string, oids []string) (map[string][]byte, error) {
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
			Shown(entry.path), entry.oid, eventDir)
	}
	if blob == nil {
		return recorded{}, fmt.Errorf("the object %s at %s could not be read", entry.oid, Shown(entry.path))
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
		return recorded{}, fmt.Errorf("the event in object %s records the kind %s, which the fold has no rule for; run %q if a newer binary wrote the log",
			entry.oid, Shown(string(e.Kind)), rebuild)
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
	if !ok || !isEventID(id) {
		return "", false
	}
	return id, true
}

// isEventID reports whether s has the shape of an event's content id: a hex
// sha-256, lower case (event.go, Event.ID). It is one definition because two
// readers ask -- the tree's paths, and a marker trailer, which is a string
// somebody else chose and so is checked for shape before it is used to look
// anything up.
func isEventID(s string) bool {
	if len(s) != idHexLen {
		return false
	}
	for i := range len(s) {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// commitTrailer is the marker a commit's message carries, and whether it
// carries one at all.
//
// It reads the message's last paragraph, which is git's own idea of where a
// trailer lives and the place commitMessage writes one: a line that reads
// like a trailer in the middle of a message is prose. The writer and the
// check have to agree on one rule, whichever it is, or a log pitmaster wrote
// would refuse itself.
func commitTrailer(object []byte) (string, bool) {
	// A commit object is its headers, an empty line, then the message. A
	// header that spans lines -- a signature does -- continues with a leading
	// space, so the first EMPTY line is the boundary whatever the headers
	// hold.
	_, message, split := bytes.Cut(object, []byte("\n\n"))
	if !split {
		return "", false
	}
	paragraphs := strings.Split(strings.TrimRight(string(message), "\n"), "\n\n")
	for line := range strings.SplitSeq(paragraphs[len(paragraphs)-1], "\n") {
		if value, carried := strings.CutPrefix(line, markerKey+":"); carried {
			return strings.TrimSpace(value), true
		}
	}
	return "", false
}

// headMarker is the marker the log's head carries, and the refusal where it
// carries none: what every write asks before it writes anything.
//
// It reads the one commit rather than walking the branch. A write decides
// about the commit it is about to append to, and the walk that judges the
// rest of the history belongs to the read that folds it (Read).
func headMarker(repo, ref, commit string) (string, error) {
	object, err := git(repo, "cat-file", "commit", commit)
	if err != nil {
		return "", fmt.Errorf("reading the log's head %s: %w", commit, err)
	}
	mark, carried := commitTrailer(object)
	switch {
	case !carried:
		return "", foreignf(ref, commit,
			"it carries no %s trailer, and every commit pitmaster writes carries one; %s", markerKey, remedy)
	case mark != markerGenesis && !isEventID(mark):
		// Judged here, before the caller compares it with anything the log
		// holds: a write looks the value up in the head's own tree, and what
		// it looks up is whatever somebody wrote in a commit message.
		return "", foreignf(ref, commit,
			"its %s trailer says %s, which is neither the id of an event nor %s; %s",
			markerKey, Shown(mark), Shown(markerGenesis), remedy)
	}
	return mark, nil
}

// foreignf reports a commit of the log pitmaster did not write, naming the
// commit and what about it says so, because whoever pushed by hand needs to
// know which commit to undo and a refusal that said only "foreign" would send
// them to read 287 of them.
func foreignf(ref, commit, format string, a ...any) error {
	return fmt.Errorf("%w: commit %s on %s: %s",
		ErrForeignCommit, commit, ref, fmt.Sprintf(format, a...))
}

// trimmed is one object id as git prints it, with the newline off.
func trimmed(out []byte) string { return string(bytes.TrimSpace(out)) }
