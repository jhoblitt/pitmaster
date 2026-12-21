package task

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// How fresh the board is, which is the one thing a board cannot say by being
// read.
//
// A board is a branch, and a copy of a branch can be behind another copy,
// ahead of it, or divergent from it. Nothing about the rows says which, so a
// reader who opens one assumes it is current -- and the hand-kept file this
// tool replaces was trusted the same way, three days stale on the day it was
// read (design, "Intent"). Compounding it, only `push` publishes: a board
// written in a clone stays in that clone until somebody remembers, so a reader
// of another copy sees a stale board with nothing saying so.
//
// NOTHING HERE REACHES THE NETWORK, and that is the decision this file turns
// on. A lag against the tip origin holds RIGHT NOW would take a fetch, and the
// design's Constraints say no network is required to read state -- which would
// be broken for the verb a person runs most, and broken in the direction that
// matters: `status` would need credentials and would fail on a train. What
// costs nothing is the remote-tracking ref, refs/remotes/origin/<branch>, which
// git itself moves on every fetch and on every successful push. That is not
// what the remote holds; it is what this copy last HEARD the remote held, and
// every rendering says so in those words. A freshness report that is itself
// silently stale is worse than none, so the qualifier is not a footnote: it is
// on the line.
//
// What cannot be reported, and is therefore not. `sync` runs on a timer and on
// a merge notification, and the plan asked for its last-run age. There is no
// such thing to read. An event carries no timestamp by design (design,
// "Ordered by position in the log, never by time"), and worse, a sync that
// found nothing new wrote nothing at all -- so even the position of sync's last
// WRITE is not the position of sync's last RUN. What the log does have is a
// position, and a shipment is sync's own act, Shipped being the one kind it
// writes and the only writer of that kind (reconcile.go, Sync). So this reports
// how many shipments the log holds and where the last one sits in it, and it
// never uses the word age. Dating one takes a clock, and the clock the log has
// is git's: the commit that appended an event carries the event's id in its
// trailer, so `git log` on the branch is what dates it (design, "history").

// OriginState is where this copy's log stands against origin's copy of it, as
// this copy last heard.
//
// The set is frozen, as the statuses are, so that a caller of the YAML writes
// against named values rather than parsing a sentence. The zero value is not
// one of them: a board rendered with no freshness read would be a board that
// lies by omission, which is the whole of what this exists to stop, so Render
// refuses it rather than printing a line it made up.
type OriginState string

const (
	// originUnasked is the zero value, and no answer. It is unexported because
	// nothing may deliberately ask for it.
	originUnasked OriginState = ""

	// OriginAbsent is a repository with no origin at all. It is a different
	// fact from having heard nothing: there is nothing to hear from, and the
	// board is this copy's alone until somebody adds a remote.
	OriginAbsent OriginState = "no_remote"

	// OriginUnheard is an origin this copy has never heard from on this
	// branch: nothing has been fetched and nothing pushed. Whether origin
	// holds a board cannot be known from here, which is the honest content of
	// the word.
	OriginUnheard OriginState = "unheard"

	// OriginInStep is a copy holding exactly what it last heard origin held.
	OriginInStep OriginState = "in_step"

	// OriginAhead is a copy holding events origin did not: `push` publishes
	// them. This is the state the hazard lives in, because only `push`
	// publishes and nothing else will.
	OriginAhead OriginState = "ahead"

	// OriginBehind is an origin that held events this copy does not: `pull`
	// takes them.
	OriginBehind OriginState = "behind"

	// OriginDiverged is both at once, which is two writers. Nothing merges two
	// logs and no verb does (design, "Published and taken, never merged").
	OriginDiverged OriginState = "diverged"
)

// originStates is every answer this copy can give about origin, which is what
// Render checks its options against.
var originStates = []OriginState{
	OriginAbsent, OriginUnheard, OriginInStep, OriginAhead, OriginBehind, OriginDiverged,
}

// Origin is where this copy's log stands against origin's, as this copy last
// heard.
//
// LastHeard is the whole of the caveat in a form a caller can act on: it is the
// commit the tracking ref holds, so a caller comparing it with the one `push`
// or `pull` last printed knows how old this answer is, which is the one thing
// no sentence here could tell it.
type Origin struct {
	State OriginState `yaml:"state"`

	// Local is the commit the read this report accompanies was made against --
	// the tip the board's own rows were folded from, and not whatever the branch
	// holds at this instant (origin).
	Local string `yaml:"local"`

	// LastHeard is the commit this copy last heard origin's branch was at, and
	// empty where it has heard nothing. It is NOT what origin holds.
	LastHeard string `yaml:"last_heard"`

	// Unpublished is how many events this copy holds that the origin it last
	// heard did not, and Untaken the other way round. Both are written even
	// when they are zero, as the board's counts are: a reader must never have
	// to tell an absent count from a count of none.
	Unpublished int `yaml:"unpublished"`
	Untaken     int `yaml:"untaken"`
}

// Shipments is what the log says about sync's own acts: how many shipments it
// holds, and where the last of them sits.
//
// It is a position and not an age, and the fields are named for that. LastAt
// is the one-based index of the last Shipped event in the log, which is what
// "the last at event 19 of 23" is read from, and it is zero where there is no
// shipment at all -- which Count is what tells apart, a log whose newest event
// is a shipment having LastAt equal to the log's length rather than zero.
type Shipments struct {
	Count  int    `yaml:"shipments"`
	LastAt int    `yaml:"last_at"`
	Last   string `yaml:"last"`
}

// Freshness is what `status` reports about how current the board it is
// printing is.
//
// Events is how many events the read this accompanies decoded, which is what
// makes a shipment's position mean something. For a log that is whole that is
// the log's length; for one that is not, it is the length of what could be read,
// because an object this binary refuses drops out of the events while its
// commit stays on the branch (Read). The board such a read renders is rendered
// beside the refusal naming that object, and the positions in it are positions
// in what decoded rather than offsets into `git log`.
//
// It is the LOG's either way, never the selection's: `--tag` narrows which rows
// are rendered, and narrowing a question does not change how fresh the answer
// is.
type Freshness struct {
	Events int       `yaml:"events"`
	Origin Origin    `yaml:"origin"`
	Sync   Shipments `yaml:"sync"`
}

// ReadFreshness is how fresh the board folded from these events is: where this
// copy stands against the origin it last heard, and where sync's last shipment
// sits in the log.
//
// It takes the events the caller already read rather than reading them again,
// and it asks about the tip that read was made against rather than resolving
// the ref a second time. Two reads of one log can describe two worlds, and a
// freshness report that disagreed with the board beside it would be the drift
// this tool exists to end.
func ReadFreshness(l *Log, events []Event) (Freshness, error) {
	origin, err := l.origin()
	if err != nil {
		return Freshness{}, err
	}
	return Freshness{Events: len(events), Origin: origin, Sync: shipmentsIn(events)}, nil
}

// origin is where this copy's branch stands against the tracking ref, with no
// network at all.
//
// IT IS ASKED ABOUT THE TIP THE LOG LAST OBSERVED, never about whatever the
// branch holds at this instant. Many agents append to one branch -- that is
// this design's premise, not its corner case -- so re-resolving the ref here
// would answer about a tip the events beside it were not read from: a document
// whose `unpublished` counted one event more than its own rows, and whose
// `local` named a commit the board was not folded from. That is the one value
// the guide tells a caller to act on, and ReadFreshness says in as many words
// that the two halves describe one read. l.tip is what makes that true: Read
// sets it to the tip it returned the events of, and OpenLog to the tip it
// opened.
//
// The relation comes from merge-base and never from the counts. Two logs that
// share no commit -- an `init` in a copy that had not heard of the published
// board, which is the one fork InitLog cannot refuse -- hold no commit of each
// other's and would count zero events apart on both sides, so counts alone would
// report two unrelated boards as in step. That is the one answer this must never give.
func (l *Log) origin() (Origin, error) {
	local := l.tip
	if local == "" {
		return Origin{}, fmt.Errorf("how fresh %s in %s is, is asked about the tip a read observed, and this log has observed none",
			l.ref, l.repo)
	}
	o := Origin{Local: local}

	heard, err := LastHeard(l.repo, l.ref)
	switch {
	case err != nil:
		return Origin{}, err
	case heard == "":
		// Nothing has been heard. Whether there is anything to hear from is a
		// question about this repository's own configuration, which is local,
		// and it is asked only here so that the ordinary path costs nothing.
		configured, cfgErr := hasOrigin(l.repo)
		if cfgErr != nil {
			return Origin{}, cfgErr
		}
		o.State = OriginUnheard
		if !configured {
			o.State = OriginAbsent
		}
		return o, nil
	}
	o.LastHeard = heard
	if heard == local {
		o.State = OriginInStep
		return o, nil
	}

	published, err := isAncestor(l.repo, local, heard)
	if err != nil {
		return Origin{}, err
	}
	held, err := isAncestor(l.repo, heard, local)
	if err != nil {
		return Origin{}, err
	}
	switch {
	case published:
		o.State = OriginBehind
	case held:
		o.State = OriginAhead
	default:
		o.State = OriginDiverged
	}
	if o.Unpublished, o.Untaken, err = countApart(l.repo, local, heard); err != nil {
		return Origin{}, err
	}
	return o, nil
}

// hasOrigin reports whether the repository names an origin to publish to.
//
// `git config --get` answers a key that is not set with the exit gitExpect
// takes for an answer, so an absent remote is a false rather than a failure.
func hasOrigin(repo string) (bool, error) {
	unset, out, err := gitExpect(repo, "config", "--get", "remote."+remoteName+".url")
	if err != nil {
		return false, fmt.Errorf("asking %s whether it has a %s: %w", repo, remoteName, err)
	}
	return !unset && strings.TrimSpace(string(out)) != "", nil
}

// countApart is how many events each of two tips holds that the other does not.
//
// `--min-parents=1` is what makes these events rather than commits: the
// branch's first commit appends none (log.go), so counting commits would report
// a genesis as an event -- which is exactly what happens between two logs that
// share no history, where each side's root is a commit the other does not hold.
//
// What it cannot exclude is a commit pitmaster did not write, which appends no
// event and is counted as one. THE TWO SIDES ARE NOT ALIKE HERE, and the
// asymmetry is stated rather than papered over:
//
//   - On the unpublished side the commit is on this copy's branch, which Read
//     walks, so the board carries the refusal that names it and the call exits
//     non-zero. The count is one too many on a board that already says it is
//     not whole.
//   - On the untaken side it is in origin's copy and NOTHING HERE HAS READ IT.
//     Read walks l.ref alone, never the tracking ref, so such a commit is
//     counted as an untaken event, the board exits zero, and the line says pull
//     takes them -- which it does. That is pull's own documented shape, not a
//     hole in it: it takes what it is given and the read that follows refuses
//     what it took, naming the commit to undo (PullLog, "What it does not do is
//     read what it fetched"). The board advising the pull cannot name it,
//     because no read of this copy has seen it.
//
// Walking the trailers of what origin holds would be a second read of a second
// chain on every board, to pre-empt a refusal the next read makes anyway. The
// asymmetry is recorded in the design and in the guide instead.
func countApart(repo, local, heard string) (unpublished, untaken int, err error) {
	out, err := git(repo, "rev-list", "--count", "--left-right", "--min-parents=1", local+"..."+heard)
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("git rev-list in %s counted %q apart, and the count is two numbers", repo, string(out))
	}
	if unpublished, err = strconv.Atoi(fields[0]); err != nil {
		return 0, 0, fmt.Errorf("git rev-list in %s counted %q apart: %w", repo, string(out), err)
	}
	if untaken, err = strconv.Atoi(fields[1]); err != nil {
		return 0, 0, fmt.Errorf("git rev-list in %s counted %q apart: %w", repo, string(out), err)
	}
	return unpublished, untaken, nil
}

// shipmentsIn is where sync's acts sit in the log.
//
// Shipped and not the actor: `sync` is the only writer of that kind (design,
// "shipped is work that merged but that nobody has accepted"), so the kind is
// the stronger statement and it does not rest on an actor string anybody can
// spell.
func shipmentsIn(events []Event) Shipments {
	var s Shipments
	for i := range events {
		if events[i].Kind != Shipped {
			continue
		}
		s.Count++
		s.LastAt = i + 1
		s.Last = events[i].Task
	}
	return s
}

// originLine is what a person reads about origin.
//
// Every line that makes a claim about what origin holds carries "as this copy
// last heard", and it comes before the claim rather than after it: the reader
// meets the qualifier first, which is the honest order for a fact that may have
// moved since. The two lines that claim nothing say plainly that nothing was
// heard, and each names the verb that would change that, because this is the
// one place in the rendering where there is something to do.
//
// A state this function has no line for panics rather than printing nothing.
// The set is frozen and Render has already refused anything outside it, so an
// unanswered one is a defect in this package -- and the failure it would
// otherwise cause is a board whose freshness is invisible, which is the failure
// this whole file exists to prevent.
func originLine(o Origin) string {
	switch o.State {
	case OriginAbsent:
		return "no origin is configured, so this board has never left this copy"
	case OriginUnheard:
		return "nothing heard from origin: push publishes this copy's board, pull takes origin's"
	case OriginInStep:
		return "in step, as this copy last heard"
	case OriginAhead:
		return fmt.Sprintf("as this copy last heard, %s unpublished: push publishes them",
			counted(o.Unpublished, "event", "events"))
	case OriginBehind:
		return fmt.Sprintf("as this copy last heard, %s untaken: pull takes them",
			counted(o.Untaken, "event", "events"))
	case OriginDiverged:
		if o.Unpublished == 0 && o.Untaken == 0 {
			// Two tips, neither containing the other, whose every exclusive
			// commit appends no event: each side holds a genesis the other does
			// not, which is two boards that share no commit at all -- the fork an
			// `init` makes in a copy that had not heard of origin's board, before
			// either has been written to. Printing
			// "0 unpublished and 0 untaken" would read as nothing to do, on the
			// one board that can never be published.
			return "as this copy last heard, diverged: this copy and origin share no commit," +
				" so this is a second board and nothing merges two logs"
		}
		return fmt.Sprintf("as this copy last heard, diverged: %d unpublished and %d untaken, and nothing merges two logs",
			o.Unpublished, o.Untaken)
	default:
		panic(fmt.Sprintf("task: the board has no freshness line for the origin state %q", o.State))
	}
}

// syncLine is what a person reads about sync, which is a position and never an
// age.
//
// "of <events>" is what makes the position legible: 19 alone says nothing, and
// 19 of 23 says the last shipment is near the end of the log while 19 of 400
// says it is not. Neither says when, and nothing here pretends to.
func syncLine(s Shipments, events int) string {
	if s.Count == 0 {
		return "no shipment recorded"
	}
	return fmt.Sprintf("%s, the last at event %d of %d",
		counted(s.Count, "shipment", "shipments"), s.LastAt, events)
}

// validFreshness refuses a rendering that was given no freshness to report.
//
// It is the Output rule applied to the second thing a board carries: the zero
// value is refused rather than defaulted, because a default here is a line
// about origin that nothing read, and a freshness report that is made up is
// worse than none at all.
func validFreshness(f Freshness) error {
	switch {
	case f.Origin.State == originUnasked:
		return fmt.Errorf("the board reports how fresh it is, and nothing read that:"+
			" ReadFreshness answers where this copy stands against %s", remoteName)
	case !slices.Contains(originStates, f.Origin.State):
		return fmt.Errorf("%q is not a state this copy can stand in against %s", f.Origin.State, remoteName)
	}
	return nil
}
