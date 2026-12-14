// Package task holds the event log that records what each task has been
// through. The log is append-only and is the single source of truth: every
// state the tool reports is folded from it, so an event that goes missing is
// state that silently disappears. Each event is addressed by the hash of its
// own content, and Event.ID owns the framing that keeps two distinct events
// from sharing an id.
//
// The log is published. It lives on a branch of the tracked repository, which
// is public, and every append is pushed, so a Reason -- and every other field
// an event carries -- holds nothing that would not go in a commit message.
//
// Every git operation in this package, read and write, runs git itself rather
// than linking a git library. The repository may be a linked worktree, a bare
// clone or an alternate; git is the only implementation that agrees with the
// git the rest of the tool runs; and the compare-and-swap an append rests on
// is git's own update-ref.
package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

// SchemaVersion is the schema this binary writes, and the newest it will read.
// Worktrees build at different times, so a binary that meets a log a newer one
// wrote refuses it: misreading the single source of truth is worse than
// stopping with a message that says how to catch up.
const SchemaVersion = 1

// rebuild is the command a refusal names, so whoever hits one knows what to
// run rather than having to work it out.
const rebuild = "make build"

// EventKind is what an event records having happened to a task.
type EventKind string

// The kinds of event the log holds. There is no criteria artifact and no
// adjudication verb in this design, so no kind records either.
//
// Each value is frozen: it is hashed into the id of every event that carries
// it and written to the log, so changing one would orphan that history.
const (
	// Registered records a task entering the log.
	Registered EventKind = "registered"

	Claimed EventKind = "claimed"
	Shipped EventKind = "shipped"
	Done    EventKind = "done"

	// Released records a blocker opening: a prerequisite's release condition,
	// merged or done, being met. It says nothing about the claim on the task
	// it names (owner, 2026-12-10).
	Released EventKind = "released"

	// Retracted records the task's last advancing judgment withdrawn,
	// whichever it was: a Done returns the task to the status it held before
	// that judgment, and a claim leaves the task unclaimed and startable
	// again (controller, 2026-12-11, extending the owner's ruling above).
	// Released, above, sounds like this kind and is unrelated to it (owner,
	// 2026-12-10).
	Retracted EventKind = "retracted"

	// Forced records a refusal overridden; Overrides names the refusal.
	Forced EventKind = "forced"

	// ClosedAtAdoption records a task that was already closed by hand before
	// the log existed.
	ClosedAtAdoption EventKind = "closed_at_adoption"

	// Adoption is the log's first event: the boundary before which the work
	// was tracked by hand.
	//
	// That is the whole of what it marks, and it marks nothing else. It is not
	// the date a check went live and no event records one, because nothing is
	// demanded of a pull request's body: the owner settled that on 2026-12-14
	// (reconcile.go's head). What the boundary bounds is the window the forge
	// is read in -- a body from before it cannot name a task the board holds,
	// the board's ids not having existed yet.
	Adoption EventKind = "adoption"
)

// ErrSchemaTooNew reports an event written to a newer schema than this binary
// knows.
var ErrSchemaTooNew = errors.New("event schema is newer than this binary understands")

// ErrSchemaMissing reports an event that carries no schema version, which no
// encoder of this package produces.
var ErrSchemaMissing = errors.New("event carries no schema version")

// Event is one thing that happened to one task.
type Event struct {
	Task string    `json:"task,omitzero"`
	Kind EventKind `json:"kind,omitzero"`

	// Actor is provenance, not identity: the authenticated login where there
	// is one, plus a free-form session label. It is a constant in practice, so
	// no gate may depend on two actors differing.
	Actor string `json:"actor,omitzero"`

	Reason string `json:"reason,omitzero"`

	// DefHash pins the task definition this event was recorded against.
	DefHash string `json:"def_hash,omitzero"`

	// Overrides names the refusal a Forced event overrides, so a later task
	// can lapse it.
	Overrides string `json:"overrides,omitzero"`

	// Parent is the log tip this event was appended at, and it is hashed into
	// the id. Without it a repeated intentional action -- the same actor, the
	// same reason, the same evidence, appended twice on purpose -- would hash
	// to one id and coalesce, and the second append would vanish.
	Parent string `json:"parent,omitzero"`

	Evidence []Result `json:"evidence,omitzero"`
}

// Result is the evidence for one of a task's criteria.
type Result struct {
	// Criterion is the position, in the task's criteria list, of the criterion
	// this result covers.
	Criterion int `json:"criterion,omitzero"`

	Command  []string `json:"command,omitzero"`
	ExitCode int      `json:"exit_code,omitzero"`
	Tail     string   `json:"tail,omitzero"`

	// Attested carries what was attested for a criterion no command can check.
	Attested string `json:"attested,omitzero"`

	// Tree is the tree an executable criterion ran against, read locally:
	// evidence naming no tree is unfalsifiable. It is recorded, never
	// verified, and it is not the tree the pull request eventually lands.
	Tree string `json:"tree,omitzero"`
}

// envelope is the wire form: the schema version, with the event's own fields
// promoted alongside it. The version lives here and not on Event because it
// describes the encoding, not the thing that happened.
type envelope struct {
	Version int `json:"v"`
	Event
}

// Encode renders e as the one line the log appends, schema version included.
func (e Event) Encode() ([]byte, error) {
	line, err := json.Marshal(envelope{Version: SchemaVersion, Event: e})
	if err != nil {
		return nil, fmt.Errorf("encoding event for task %s: %w", e.Task, err)
	}
	return line, nil
}

// Decode reads one encoded event, refusing a schema this binary cannot read.
func Decode(line []byte) (Event, error) {
	var env envelope
	if err := json.Unmarshal(line, &env); err != nil {
		return Event{}, fmt.Errorf("decoding event: %w", err)
	}
	switch {
	case env.Version < 1:
		return Event{}, fmt.Errorf("%w: it reads as version %d", ErrSchemaMissing, env.Version)
	case env.Version > SchemaVersion:
		return Event{}, fmt.Errorf("%w: the log is at version %d and this binary reads version %d, so run %q to rebuild it",
			ErrSchemaTooNew, env.Version, SchemaVersion, rebuild)
	}
	return env.Event, nil
}

// idDomain separates this hash from any other content hash the tool grows. It
// carries no version for the same reason ID hashes none: see ID.
const idDomain = "pitmaster.event"

// ID is the event's content id, the hex sha-256 of its fields in a framing
// fixed for good.
//
// The schema version is deliberately not hashed, and the id is deliberately
// not the hash of Encode's output. The wire envelope exists in order to
// evolve, while an id is quoted by the Parent of every event appended after
// it; hashing the envelope would rewrite every id in the log the first time a
// field was added or a tag renamed, and with it every Parent that pointed at
// one.
func (e Event) ID() string {
	sum := sha256.Sum256(e.canonical())
	return hex.EncodeToString(sum[:])
}

// canonical renders e for the hash: every field, in a fixed order, each framed
// by its own length. The framing is what makes the rendering injective --
// plain concatenation would let Task "ab" with Kind "c" collide with Task "a"
// and Kind "bc" -- and nothing here ranges over a map, whose order Go leaves
// unspecified and which would make the id differ between two runs over one
// event.
func (e Event) canonical() []byte {
	buf := make([]byte, 0, 256)
	buf = appendFramed(buf, idDomain)
	buf = appendFramed(buf, e.Task)
	buf = appendFramed(buf, string(e.Kind))
	buf = appendFramed(buf, e.Actor)
	buf = appendFramed(buf, e.Reason)
	buf = appendFramed(buf, e.DefHash)
	buf = appendFramed(buf, e.Overrides)
	buf = appendFramed(buf, e.Parent)
	// A nil evidence list and an empty one both render as a count of zero: no
	// evidence is no evidence, and the two mean the same thing.
	buf = appendFramed(buf, strconv.Itoa(len(e.Evidence)))
	for _, r := range e.Evidence {
		buf = appendFramed(buf, strconv.Itoa(r.Criterion))
		buf = appendFramed(buf, strconv.Itoa(len(r.Command)))
		for _, arg := range r.Command {
			buf = appendFramed(buf, arg)
		}
		buf = appendFramed(buf, strconv.Itoa(r.ExitCode))
		buf = appendFramed(buf, r.Tail)
		buf = appendFramed(buf, r.Attested)
		buf = appendFramed(buf, r.Tree)
	}
	return buf
}

// appendFramed appends s to buf behind its byte length, so a reader can only
// cut the result back into the fields it was built from one way.
func appendFramed(buf []byte, s string) []byte {
	buf = strconv.AppendInt(buf, int64(len(s)), 10)
	buf = append(buf, ':')
	return append(buf, s...)
}
