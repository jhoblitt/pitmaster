// Package task holds the event log that records what each task has been
// through. The log is append-only and is the single source of truth: every
// state the tool reports is folded from it, so an event that goes missing is
// state that silently disappears. Each event is addressed by the hash of its
// own content, and Event.ID owns the framing that keeps two distinct events
// from sharing an id.
//
// Everything about a task is here. Its id, its title, its tags, what it
// depends on and the acceptance criteria that say what finishing it means are
// all folded from the log, beside the status; nothing reads a repository's
// documentation. A definition kept in a repository's plan files is reviewable
// by whoever reads the diff and writable by anybody with a file write, and
// reviewable is not controlled: if the rules a gate checks against can be
// edited outside the gate there is no gate (design, "What pitmaster owns").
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
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

// SchemaVersion is the newest schema this binary reads and writes. Worktrees
// build at different times, so a binary that meets a log a newer one wrote
// refuses it: misreading the single source of truth is worse than stopping
// with a message that says how to catch up.
//
// Version 3 is version 2 and the kinds Removed and Restored. An event is
// written at the oldest version that holds its kind (schemas), so a log keeps
// every reader it can: what locks a version 2 binary out is a removal, which
// it would have to misread, and not the first `add` a newer binary makes.
//
// Version 4 is version 3 and the kinds Conflicted and Unconflicted, with the
// field they carry. A binary that skipped one would call a task ready whose
// start is refused, and would start it.
//
// Version 5 is version 4 and the kind Prioritized, with the field it carries. A
// binary that skipped one would put the tasks in an order the log does not say.
const SchemaVersion = 5

// MinSchemaVersion is the oldest schema this binary will read.
//
// Version 1 held a task's definition in the tracked repository's plan files
// and recorded a result's evidence in interpreted fields, so a version 1 event
// read by this binary would decode into a shape whose fields mean something
// else -- which is a misread rather than a refusal. There is no reader for one
// and no converter: the only log that ever held them was thrown away when the
// definitions became events.
const MinSchemaVersion = 2

// rebuild is the command a refusal names, so whoever hits one knows what to
// run rather than having to work it out.
const rebuild = "make build"

// EventKind is what an event records having happened to a task.
type EventKind string

// The kinds of event the log holds, which are the acts the verbs perform.
//
// Each value is frozen: it is hashed into the id of every event that carries
// it and written to the log, so changing one would orphan that history.
//
// The first six write what a task IS. Added carries a whole definition and
// the rest carry one change each, which is the split the verbs have: `add` is
// one act that brings a task into existence, and a reader of the log wants its
// origin in one place rather than reassembled from four events, while every
// later change is somebody's own act and says so. A whole-task event per
// change would re-record every criterion to add a tag, and the fold would have
// nothing to say about what actually moved.
//
// Nothing here is ever erased. A removal is an event the fold applies -- see
// Undepended -- because an earlier answer stays in the log: a dependency that
// was real on Monday and was dropped on Wednesday is a true account of what
// happened, and a log on a branch exists to prevent the Monday being erased.
const (
	// Added records a task entering the log, carrying the whole of what it is:
	// Title, Tags, Dependencies and Criteria. A second Added for a task the
	// board already holds is refused before it is written (Board.Validate):
	// re-running a file is a duplicate id and not an update.
	Added EventKind = "added"

	// Depended adds every dependency it names to the task's list. A dependency
	// is one task id and nothing else -- no gate dimension and no release
	// condition -- and it must name a task the board holds.
	Depended EventKind = "depended"

	// Undepended removes every dependency it names from the task's list.
	//
	// It is a removal the fold APPLIES and not a deletion: the Depended event
	// that put the dependency there stays in the log and stays readable, and
	// what changes is the set the fold accumulates. Removing a dependency the
	// task does not hold folds to nothing at all, the fold being total and
	// unable to refuse anything; the verb refuses it instead, because an event
	// that changes nothing is a mistyped id nearly every time.
	Undepended EventKind = "undepended"

	// CriteriaSet replaces the task's acceptance criteria with the ones it
	// carries. The list is ordered and each criterion is named, so a result
	// names what it answers and inserting one renumbers nothing.
	CriteriaSet EventKind = "criteria_set"

	// Tagged sets every tag it names, replacing that key's value where the
	// task already carries one. A unit is a tag: which unit a task belongs to
	// is not a field, because in the first consumer it was read from the name
	// of the file somebody filed the heading in.
	Tagged EventKind = "tagged"

	// Untagged removes every tag key it names, as Undepended removes a
	// dependency and for the same reasons.
	Untagged EventKind = "untagged"

	// Prioritized sets the task's priority to the one it carries, replacing what
	// it was. It is an event of its own under `add` too, for the second of
	// Conflicted's reasons: an Added that carried one would lock an older binary
	// out of a kind it reads.
	Prioritized EventKind = "prioritized"

	// Started records a task taken up: the claim the start gate guards.
	Started EventKind = "started"

	// Stopped records a claim given up, which leaves the task startable again
	// with no override anywhere. An implementer dying mid-task is routine, and
	// a force for the ordinary case is how an override becomes standard
	// procedure in week one.
	Stopped EventKind = "stopped"

	// Recorded records results for a task that stays in progress. A result is
	// written when it happens rather than assembled at the end: one assembled
	// at close time is a claim about runs whose output nobody still has,
	// against trees that have since moved.
	Recorded EventKind = "recorded"

	// Closed records a task accepted against its criteria, with the results
	// that answer whatever the log does not already hold an answer for.
	Closed EventKind = "closed"

	// Shipped records work of the task merging, which nobody has accepted. It
	// is the state the first consumer's measurement proved must exist: in the
	// records this tool replaces, work that had merged and work still under
	// way looked identical, and eighteen finished tasks sat unaccepted with
	// nothing saying so.
	Shipped EventKind = "shipped"

	// Retracted records the task's acceptance withdrawn.
	Retracted EventKind = "retracted"

	// Forced records one refusal overridden; Overrides names the refusal.
	//
	// It is one event per refusal waived, and the act the override permitted is
	// appended behind it in the same batch: a --force that waived three
	// refusals is three of these and then the start or the close, four commits
	// under one compare-and-swap. One event per refusal is what keeps one
	// commit to one event, and what makes the fold's set of overrides a set of
	// facts rather than one entry naming several (gate.go, cleared).
	Forced EventKind = "forced"

	// Removed records a task taken off the board, because nobody will do it.
	// It is an event and not a deletion: the definition, the results and the
	// history stay in the log, and what changes is that no total counts the
	// task and no gate lets work on it through.
	Removed EventKind = "removed"

	// Restored records a removed task put back where its definition says.
	Restored EventKind = "restored"

	// Conflicted records that the task and every task it names may not be in
	// progress together. A conflict has no direction: Task is the end somebody
	// typed and Conflicts the others, and the fold reads one the same way from
	// either (fold.go, conflicts).
	//
	// It is an event of its own under `add` too, and never a field of Added. A
	// conflict is a fact about two tasks, so neither one's origin is where it
	// belongs; and an Added that carried one would lock an older binary out of a
	// kind it reads.
	Conflicted EventKind = "conflicted"

	// Unconflicted drops the conflict between the task and every task it names,
	// whichever end declared it. As with Undepended, the event that declared it
	// stays in the log.
	Unconflicted EventKind = "unconflicted"
)

// verbs is the verb somebody types to produce an event of each kind.
//
// A KIND IS NOT A VERB. Every kind is past tense, because it records what
// happened, so a sentence about what cannot happen needs the verb instead: the
// kind rendered where the verb belonged printed "there is nothing to closed",
// "there is nothing to recorded" and, worst of the seven, "there is nothing to
// criteria_set" (owner, 2026-12-21; board.go, (*working).defined, which is the
// one message that was built that way).
//
// Forced is the one kind no verb of its own writes, so its answer is empty:
// --force is a flag on the act it permitted, and that act's own event is the
// one behind it in the log (design, "There is no force verb"). Naming a `force`
// verb here would send a reader to a command this binary removed. No message
// about an act can reach it either, the board having nothing to say about a
// forced event (board.go, admit), and verbOf panics rather than printing the
// empty answer into a sentence.
//
// Shipped's verb is sync, which is the only writer of that kind
// (freshness.go, shipmentsIn).
//
// It is total over the kinds and checked when the package loads, as the fold's
// tables are: a kind with no verb is not a status reported wrongly but a
// sentence that names nothing.
var verbs = map[EventKind]string{
	Added:       "add",
	Depended:    "depend",
	Undepended:  "undepend",
	CriteriaSet: "criteria",
	Tagged:      "tag",
	Untagged:    "untag",
	Started:     "start",
	Stopped:     "stop",
	Recorded:    "record",
	Closed:      "close",
	Shipped:     "sync",
	Retracted:   "retract",
	Forced:      "",
	Removed:     "remove",
	Restored:    "restore",

	Conflicted:   "conflict",
	Unconflicted: "unconflict",
	Prioritized:  "prioritize",
}

// schemas is the version an event of each kind is written at: the oldest that
// holds the kind. A binary reads any kind at any version it knows, so this is
// what an older one is told and nothing here is read back.
//
// It is total over the kinds and checked when the package loads. A kind left
// out would be written at a version whose readers have no rule for it, which is
// the misreading the version exists to prevent.
var schemas = map[EventKind]int{
	Added:       2,
	Depended:    2,
	Undepended:  2,
	CriteriaSet: 2,
	Tagged:      2,
	Untagged:    2,
	Started:     2,
	Stopped:     2,
	Recorded:    2,
	Closed:      2,
	Shipped:     2,
	Retracted:   2,
	Forced:      2,
	Removed:     3,
	Restored:    3,

	Conflicted:   4,
	Unconflicted: 4,
	Prioritized:  5,
}

func init() {
	for _, kind := range kinds {
		if v := schemas[kind]; v < MinSchemaVersion || v > SchemaVersion {
			panic(fmt.Sprintf("task: an event of kind %q would be written at schema version %d, and this binary reads %d to %d",
				kind, v, MinSchemaVersion, SchemaVersion))
		}
	}
	if len(schemas) != len(kinds) {
		panic(fmt.Sprintf("task: the schema table holds %d answers for %d kinds, so one of them names a kind the log does not hold",
			len(schemas), len(kinds)))
	}
}

func init() {
	for _, kind := range kinds {
		if _, ok := verbs[kind]; !ok {
			panic(fmt.Sprintf("task: nothing says which verb writes an event of kind %q", kind))
		}
	}
	if len(verbs) != len(kinds) {
		panic(fmt.Sprintf("task: the verb table holds %d answers for %d kinds, so one of them names a kind the log does not hold",
			len(verbs), len(kinds)))
	}
	if verbs[Forced] != "" {
		panic("task: --force is a flag on the act it permitted, so no verb of its own writes a forced event")
	}
}

// verbOf is the verb a message names when it has an event and needs the act
// somebody typed. A kind no verb writes is a defect in the caller rather than
// something a log held -- the kinds are frozen and the table is checked when
// the package loads -- so it panics rather than leaving a hole in a sentence.
func verbOf(k EventKind) string {
	verb, ok := verbs[k]
	if !ok || verb == "" {
		panic(fmt.Sprintf("task: nothing says which verb writes an event of kind %q", k))
	}
	return verb
}

// ErrSchemaTooNew reports an event written to a newer schema than this binary
// knows.
var ErrSchemaTooNew = errors.New("event schema is newer than this binary understands")

// ErrSchemaTooOld reports an event written to a schema this binary no longer
// reads.
var ErrSchemaTooOld = errors.New("event schema is older than this binary reads")

// ErrSchemaMissing reports an event that carries no schema version, which no
// encoder of this package produces.
var ErrSchemaMissing = errors.New("event carries no schema version")

// Event is one thing that happened to one task.
//
// The definition fields -- Title, Tags, Dependencies, Criteria -- are the
// task's own, and which of them an event means is its Kind's answer: Added
// carries all four, Tagged carries Tags alone, Depended and Undepended carry
// Dependencies alone. The fold's definition table is where that mapping lives,
// total over the kinds and checked when the package loads, so a kind nobody
// gave an answer for is a panic rather than an event that silently writes
// nothing.
type Event struct {
	Task string    `json:"task,omitzero"`
	Kind EventKind `json:"kind,omitzero"`

	// Actor is provenance, not identity: the authenticated login where there
	// is one, plus a free-form session label. It is a constant in practice, so
	// no gate may depend on two actors differing.
	Actor string `json:"actor,omitzero"`

	Reason string `json:"reason,omitzero"`

	// Title is the task's title, which Added carries.
	Title string `json:"title,omitzero"`

	// Tags are the tags Tagged sets and Untagged removes, and the whole set
	// Added carries. A removal carries the key with an empty value: the key is
	// what identifies a tag, and a removal that had to repeat the value would
	// refuse to remove a tag whose value the caller misremembered.
	Tags []Tag `json:"tags,omitzero"`

	// Dependencies are the task ids Depended adds and Undepended removes, and
	// the whole list Added carries.
	Dependencies []string `json:"dependencies,omitzero"`

	// Criteria are the acceptance criteria Added and CriteriaSet carry. Both
	// state the whole list: a criterion is named rather than numbered, and the
	// list is ordered, so stating it whole is what keeps the order somebody
	// wrote rather than the order events happened to land in.
	Criteria []Criterion `json:"criteria,omitzero"`

	// Results are the evidence Recorded and Closed carry, each answering one
	// criterion by name.
	Results []Result `json:"results,omitzero"`

	// CriteriaPin pins the acceptance criteria this judgment was made against,
	// by content hash. Criteria can be rewritten after the fact, and without
	// the pin a rewrite would silently re-interpret a judgment already made;
	// reconciliation reports a task whose criteria moved after the acceptance
	// pinned them.
	CriteriaPin string `json:"criteria_pin,omitzero"`

	// Overrides names the refusal a Forced event overrides, by the fact it
	// names rather than by the act that met it, so a later gate asking the same
	// question finds it covered (gate.go, Refusal.Name).
	//
	// It is one name and not a list, and that is why --force records an event
	// per refusal: one event says one thing, and what was waived is counted by
	// counting them.
	Overrides string `json:"overrides,omitzero"`

	// Parent is the log tip this event was appended at, and it is hashed into
	// the id. Without it a repeated intentional action -- the same actor, the
	// same reason, the same evidence, appended twice on purpose -- would hash
	// to one id and coalesce, and the second append would vanish.
	Parent string `json:"parent,omitzero"`

	// Conflicts are the task ids Conflicted declares a conflict with and
	// Unconflicted drops one with.
	Conflicts []string `json:"conflicts,omitzero"`

	// Priority is the priority Prioritized sets. One set to 0 carries nothing
	// here, 0 being what a task nobody gave a priority has.
	Priority int64 `json:"priority,omitzero"`
}

// Tag is one `key: value` pair. Kubernetes label semantics: see ValidTag.
type Tag struct {
	Key   string `json:"key" yaml:"key"`
	Value string `json:"value,omitzero" yaml:"value"`
}

// Result is the evidence for one of a task's acceptance criteria.
//
// The nesting puts what pitmaster understands on different lines from what it
// merely stores. Criterion names an obligation the task declares and Tree
// points at something somebody can check out; everything else a result has to
// say goes in Data, which the tool does not read.
type Result struct {
	// Criterion is the name of the criterion this result answers. A result
	// that referred to a criterion by position would mean that inserting one
	// silently renumbered every reference already recorded.
	Criterion string `json:"criterion,omitzero" yaml:"criterion"`

	// Tree is the tree the result was produced against, so that "the tests
	// passed" has a referent somebody can check out and re-run; evidence
	// naming no tree is unfalsifiable. It is optional, because a task with no
	// code has no tree and forcing one would mean an empty field or a lie, and
	// it is omitted from a rendering rather than emitted empty: `history`
	// writes results back out, and `tree: ""` there would read as a tree
	// somebody recorded as nothing.
	Tree string `json:"tree,omitzero" yaml:"tree,omitempty"`

	// Data is everything else the result says, and it is never interpreted. An
	// exit code, an output tail, an attestation, a pull request, a setting
	// somebody changed: all of them are keys here, and none of them is a field
	// this package privileges. `exit: 0` is as acceptable to the gate as
	// `exit: 1`, and what judges an answer is a person reading it.
	//
	// It is required and must say something. A result that said nothing would
	// record that somebody answered a criterion and nothing about how.
	Data map[string]any `json:"data,omitzero" yaml:"data"`
}

// envelope is the wire form: the schema version, with the event's own fields
// promoted alongside it. The version lives here and not on Event because it
// describes the encoding, not the thing that happened.
type envelope struct {
	Version int `json:"v"`
	Event
}

// Encode renders e as the one line the log appends, schema version included.
//
// A kind this binary does not know is given the newest version. No verb writes
// one, the append refusing it (log.go, AppendAt).
func (e Event) Encode() ([]byte, error) {
	version, known := schemas[e.Kind]
	if !known {
		version = SchemaVersion
	}
	line, err := json.Marshal(envelope{Version: version, Event: e})
	if err != nil {
		return nil, fmt.Errorf("encoding event for task %s: %w", e.Task, err)
	}
	return line, nil
}

// Decode reads one encoded event, refusing a schema this binary cannot read.
//
// Numbers inside a result's Data decode to json.Number and not to float64, so
// that a number keeps the exact text it was written with. The id is the hash
// of a rendering that includes Data, and the log verifies every event against
// its own id on read (log.go, recordedAt), so a number that re-rendered as
// `1e+21` where it was written `1000000000000000000000` would read as an event
// somebody had edited.
func Decode(line []byte) (Event, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	var env envelope
	if err := dec.Decode(&env); err != nil {
		return Event{}, fmt.Errorf("decoding event: %w", err)
	}
	switch {
	case env.Version < 1:
		return Event{}, fmt.Errorf("%w: it reads as version %d", ErrSchemaMissing, env.Version)
	case env.Version < MinSchemaVersion:
		return Event{}, fmt.Errorf("%w: the event reads as version %d and this binary reads version %d and newer",
			ErrSchemaTooOld, env.Version, MinSchemaVersion)
	case env.Version > SchemaVersion:
		return Event{}, fmt.Errorf("%w: the log is at version %d and this binary reads version %d, so run %q to rebuild it",
			ErrSchemaTooNew, env.Version, SchemaVersion, rebuild)
	}
	if err := env.validate(); err != nil {
		return Event{}, err
	}
	return env.Event, nil
}

// validate refuses an event whose constrained fields nothing downstream could
// handle, and it is the whole reason "printable by construction" is a fact
// rather than a hope.
//
// It runs where an event comes OFF the branch, which is the only boundary that
// settles it: the log is a branch and a branch is a thing people push to, so
// every verb refusing a malformed id protects no reader -- a hand-made commit
// carrying one still reaches the fold, and a foreign commit's events are
// rendered rather than dropped. The rules are the write path's own functions,
// so the two cannot drift: an id, a dependency, an actor, a tag and a
// criterion's name are checked here by the same code that refuses them when a
// verb writes one.
//
// What is NOT checked here is what is legitimately free-form and cannot be
// constrained: a title, a criterion's text, a command, a reason, and every key
// and value of a result's data map. Those are quoted and bounded at every
// print site instead (status.go, THE RULE).
//
// A refusal here is per event and names the object it came from, which is the
// log layer's existing answer for anything it cannot read: the rest of the log
// still folds (log.go, Read).
func (e Event) validate() error {
	if e.Task != "" {
		if err := ValidID(e.Task); err != nil {
			return err
		}
	}
	if e.Actor != "" {
		if err := ValidActor(e.Actor); err != nil {
			return err
		}
	}
	if e.Overrides != "" {
		// A refusal name carries an id, an actor or a criterion's name behind
		// its own separator, so the parts are constrained already; what this
		// adds is that the whole of it prints.
		if err := printable("override", e.Overrides); err != nil {
			return err
		}
	}
	for _, on := range e.Dependencies {
		if err := ValidID(on); err != nil {
			return fmt.Errorf("the event for %s names a dependency that is not a task id: %w", e.Task, err)
		}
	}
	for _, with := range e.Conflicts {
		if err := ValidID(with); err != nil {
			return fmt.Errorf("the event for %s names a conflict that is not a task id: %w", e.Task, err)
		}
	}
	for _, t := range e.Tags {
		if err := ValidTag(t.Key, t.Value); err != nil {
			return fmt.Errorf("the event for %s: %w", e.Task, err)
		}
	}
	if err := validateCriteria(e.Task, e.Criteria); err != nil {
		return err
	}
	for _, r := range e.Results {
		if err := ValidCriterionName(r.Criterion); err != nil {
			return fmt.Errorf("the event for %s carries a result whose %w", e.Task, err)
		}
	}
	return nil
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
// and Kind "bc" -- and nothing here ranges over a Go map, whose order the
// language leaves unspecified and which would make the id differ between two
// runs over one event.
//
// A result's Data is the one part that is not a string: it is framed as the
// JSON encoding of itself, which orders a map's keys and is therefore the one
// deterministic rendering of an arbitrary value this package does not have to
// write twice.
//
// Conflicts is framed behind everything else, and only by an event that carries
// any. Framed as an empty list on the rest, it would rewrite the id of every
// event written before there were conflicts, and with it every Parent quoting
// one. The rendering stays injective: a reader who has cut every earlier field
// is either at the end or at the count of this one. Priority follows it for the
// same reason, behind its own name, which no count reads as.
func (e Event) canonical() []byte {
	buf := make([]byte, 0, 256)
	buf = appendFramed(buf, idDomain)
	buf = appendFramed(buf, e.Task)
	buf = appendFramed(buf, string(e.Kind))
	buf = appendFramed(buf, e.Actor)
	buf = appendFramed(buf, e.Reason)
	buf = appendFramed(buf, e.Title)

	buf = appendFramed(buf, strconv.Itoa(len(e.Tags)))
	for _, t := range e.Tags {
		buf = appendFramed(buf, t.Key)
		buf = appendFramed(buf, t.Value)
	}

	buf = appendFramed(buf, strconv.Itoa(len(e.Dependencies)))
	for _, on := range e.Dependencies {
		buf = appendFramed(buf, on)
	}

	buf = appendFramed(buf, strconv.Itoa(len(e.Criteria)))
	for _, c := range e.Criteria {
		buf = appendFramed(buf, c.Name)
		buf = appendFramed(buf, c.Text)
		buf = appendFramed(buf, c.Command)
	}

	// A nil result list and an empty one both render as a count of zero: no
	// evidence is no evidence, and the two mean the same thing.
	buf = appendFramed(buf, strconv.Itoa(len(e.Results)))
	for _, r := range e.Results {
		buf = appendFramed(buf, r.Criterion)
		buf = appendFramed(buf, r.Tree)
		buf = appendFramed(buf, string(jsonOf(r.Criterion, r.Data)))
	}

	buf = appendFramed(buf, e.CriteriaPin)
	buf = appendFramed(buf, e.Overrides)
	buf = appendFramed(buf, e.Parent)

	if len(e.Conflicts) > 0 {
		buf = appendFramed(buf, strconv.Itoa(len(e.Conflicts)))
		for _, with := range e.Conflicts {
			buf = appendFramed(buf, with)
		}
	}
	if e.Priority != 0 {
		buf = appendFramed(buf, "priority")
		buf = appendFramed(buf, strconv.FormatInt(e.Priority, 10))
	}
	return buf
}

// jsonOf renders a result's free-form data for the hash.
//
// Data that will not encode is a defect in the caller rather than something a
// log can hold: ValidateResults refuses one at the door, every decode of an
// event produces encodable data by construction, and nothing else builds a
// Result. The alternative to panicking is an id computed from a rendering that
// silently dropped a field, which would give two different results one id.
func jsonOf(criterion string, data map[string]any) []byte {
	if len(data) == 0 {
		return []byte("{}")
	}
	out, err := json.Marshal(data)
	if err != nil {
		panic(fmt.Sprintf("task: the data of the result for criterion %q does not encode: %v", criterion, err))
	}
	return out
}

// appendFramed appends s to buf behind its byte length, so a reader can only
// cut the result back into the fields it was built from one way.
func appendFramed(buf []byte, s string) []byte {
	buf = strconv.AppendInt(buf, int64(len(s)), 10)
	buf = append(buf, ':')
	return append(buf, s...)
}
