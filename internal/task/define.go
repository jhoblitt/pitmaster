package task

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// This file is the writing half of the definition: the events that say what a
// task IS, and the one call that puts them on the board.
//
// The constructors exist so that the mapping from a verb to the fields its
// event carries lives in one place beside the fold's table that reads them. A
// caller that built an Event by hand could set Criteria on a Tagged event,
// which the fold would silently ignore -- the definition table answers by kind
// -- and nothing would ever say that the criteria had not been written.

// AddEvent is the event `add` writes: a whole definition, in one act.
//
// One event and not four. `add` brings a task into existence, and a reader of
// the log wants its origin in one place rather than reassembled from a
// registration, a dependency event, a criteria event and a tag event; every
// later change is somebody's own act and gets a kind of its own, which is what
// says who changed what. A whole-task event per change would re-record every
// criterion to add a tag.
func AddEvent(def Def, actor, reason string) Event {
	return Event{
		Task: def.ID, Kind: Added, Actor: actor, Reason: reason,
		Title:        def.Title,
		Tags:         TagsOf(def.Tags),
		Dependencies: slices.Clone(def.Dependencies),
		Criteria:     slices.Clone(def.Criteria),
	}
}

// DependEvent is the event `depend` writes: the task waits on every id it
// names.
func DependEvent(id string, on []string, actor, reason string) Event {
	return Event{
		Task: id, Kind: Depended, Actor: actor, Reason: reason,
		Dependencies: slices.Clone(on),
	}
}

// UndependEvent is the event `undepend` writes.
//
// It is an event the fold applies and not a deletion: the Depended event that
// put the dependency there stays in the log, because an earlier answer stays
// in the log -- a prerequisite that was real on Monday and was dropped on
// Wednesday is a true account of what happened, and erasing the Monday is what
// a log on a branch exists to prevent.
func UndependEvent(id string, on []string, actor, reason string) Event {
	return Event{
		Task: id, Kind: Undepended, Actor: actor, Reason: reason,
		Dependencies: slices.Clone(on),
	}
}

// CriteriaEvent is the event `criteria` writes: the whole list, in order.
func CriteriaEvent(id string, criteria []Criterion, actor, reason string) Event {
	return Event{
		Task: id, Kind: CriteriaSet, Actor: actor, Reason: reason,
		Criteria: slices.Clone(criteria),
	}
}

// TagEvent is the event `tag` writes: every pair it names is set, replacing
// that key's value where the task already carries one.
func TagEvent(id string, tags map[string]string, actor, reason string) Event {
	return Event{
		Task: id, Kind: Tagged, Actor: actor, Reason: reason,
		Tags: TagsOf(tags),
	}
}

// UntagEvent is the event that removes tag keys. The value is empty, the key
// being what identifies a tag: a removal that had to repeat the value would
// refuse to remove a tag whose value the caller misremembered.
func UntagEvent(id string, keys []string, actor, reason string) Event {
	tags := make([]Tag, 0, len(keys))
	for _, key := range keys {
		tags = append(tags, Tag{Key: key})
	}
	return Event{Task: id, Kind: Untagged, Actor: actor, Reason: reason, Tags: tags}
}

// Define writes definition events: it judges the whole batch against the board
// and appends it, or writes nothing at all.
//
// A list is validated whole and written whole. A defect on the three-hundredth
// line of a file leaves nothing written, rather than two hundred and
// ninety-nine tasks and no way to tell which -- and since the batch is judged
// in order against the board each earlier event in it would have produced, a
// file whose third task depends on its first is one somebody can write.
//
// The append is one compare-and-swap for the whole batch, however many events
// it carries (log.go, (*Log).AppendAt), so a lost race leaves the board
// exactly as it was and the answer is to read it and decide again.
//
// It refuses rather than gating. Whether a task may be started or accepted is
// a question about where it stands, asked at the moment of the act and
// answered with a named refusal an override can quote; what is wrong with a
// definition is not something an override should be able to wave through, so
// it is an error.
func Define(l *Log, d Folded, events ...Event) error {
	if len(events) == 0 {
		return errors.New("a definition is written by at least one event, and none was given")
	}
	for i := range events {
		if strings.TrimSpace(events[i].Task) == "" {
			return fmt.Errorf("event %d names no task", i+1)
		}
		if strings.TrimSpace(events[i].Actor) == "" {
			return fmt.Errorf("event %d, about %s, records who acted, and no actor was given", i+1, Shown(events[i].Task))
		}
	}
	if err := d.board.Validate(events); err != nil {
		return err
	}
	return l.AppendAt(d.tip, events...)
}
