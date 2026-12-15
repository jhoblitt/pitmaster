package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// This file reads what a `-f` flag is given: the YAML `add` brings tasks into
// existence from, and the list `criteria` states whole. The keys are the
// design's, and they are task.Def's own, so the same names go out through
// `show` as come in here.
//
// Three properties the design states, and they are why this is more than one
// Decode call:
//
// A LIST IS VALIDATED WHOLE AND WRITTEN WHOLE. A defect on the three-hundredth
// entry leaves nothing written. The append is already whole -- task.Define
// judges a batch against the board and appends it under one compare-and-swap --
// so what is left for this layer is that a file producing one bad entry
// produces no events at all, and that the error names WHICH entry: a reader
// told only "line 902" of a generated file has to count mappings by hand.
//
// AN UNKNOWN KEY IS REFUSED, for the reason a configuration reader refuses one:
// a misspelled key that is silently ignored leaves a field empty and nobody
// notices. The refusal is this file's own rather than the decoder's
// KnownFields, for two reasons: KnownFields reports a Go type name
// ("field titel not found in type cli.taskSpec"), which is not a sentence about
// a task; and a yaml.Node carries the line, so the message can name the entry,
// the key and the line at once.
//
// THE CONTENT IS RECORDED, NEVER THE PATH. Nothing here keeps the path, and no
// event carries one: what a file states is turned into events and the file is
// forgotten, so editing or deleting it afterwards changes nothing and feeding
// the same `add` file again is a duplicate-id error rather than an update.
//
// Everything a file holds is untrusted, which is THE RULE (task/status.go): no
// value read here reaches a terminal as a bare %s -- and that includes the
// DECODER'S OWN ERROR, which quotes the input it choked on, so a file's escapes
// would otherwise reach the terminal through the message refusing the file. See
// unreadable.

// The keys a file is written with. They are the design's, and they are the
// yaml tags of task.Def and task.Criterion -- a field added there with a tag
// this list does not name is refused here, which is the safe direction and
// says the key by name.
var (
	taskKeys      = []string{"id", "title", "tags", "dependencies", "criteria"}
	criterionKeys = []string{"name", "text", "command"}
)

// The keys that hold a list. A file states one task, or `tasks:` holding a
// sequence of them; a criteria file states `criteria:`, the same key a task
// carries its own criteria under, so a block moves between the two unedited.
const (
	tasksKey    = "tasks"
	criteriaKey = "criteria"
)

// readTasks reads the tasks a file states: one mapping, or `tasks:` holding a
// sequence of them.
//
// Nothing is written until every entry has been read, so a file whose
// three-hundredth task is malformed puts none of the other two hundred and
// ninety-nine on the board.
func readTasks(src string, stdin io.Reader) ([]task.Def, error) {
	data, err := readSource(src, stdin)
	if err != nil {
		return nil, err
	}
	root, err := document(data, src)
	if err != nil {
		return nil, err
	}
	list, listed := mappingKey(root, tasksKey)
	if !listed {
		def, defErr := readTask(root, "the task in "+src)
		if defErr != nil {
			return nil, defErr
		}
		return []task.Def{def}, nil
	}
	// The list form holds `tasks:` and nothing else. A file mixing it with a
	// task's own keys is one somebody wrote two ways at once, and taking
	// either half would be taking a guess.
	if keyErr := knownKeys(root, src, []string{tasksKey}); keyErr != nil {
		return nil, keyErr
	}
	entries, err := sequence(list, src, tasksKey, "task")
	if err != nil {
		return nil, err
	}
	defs := make([]task.Def, 0, len(entries))
	for i, entry := range entries {
		def, defErr := readTask(entry, fmt.Sprintf("task %d of %s", i+1, src))
		if defErr != nil {
			return nil, defErr
		}
		defs = append(defs, def)
	}
	return defs, nil
}

// readCriteria reads the acceptance criteria a file states, which is the whole
// list: `criteria:` holding a sequence.
//
// It carries no `task:` key. Every verb that acts on a task names it as a
// positional argument and `-f` supplies the rest, so a task named in the file
// as well would be a second answer to a question already settled (design, "The
// verbs").
func readCriteria(src string, stdin io.Reader) ([]task.Criterion, error) {
	data, err := readSource(src, stdin)
	if err != nil {
		return nil, err
	}
	root, err := document(data, src)
	if err != nil {
		return nil, err
	}
	if keyErr := knownKeys(root, src, []string{criteriaKey}); keyErr != nil {
		return nil, keyErr
	}
	list, listed := mappingKey(root, criteriaKey)
	if !listed {
		return nil, usagef("%s states no %s: list, and a criteria file is that list", src, criteriaKey)
	}
	entries, err := sequence(list, src, criteriaKey, "criterion")
	if err != nil {
		return nil, err
	}
	criteria := make([]task.Criterion, 0, len(entries))
	for i, entry := range entries {
		c, critErr := readCriterion(entry, fmt.Sprintf("criterion %d of %s", i+1, src))
		if critErr != nil {
			return nil, critErr
		}
		criteria = append(criteria, c)
	}
	return criteria, nil
}

// typeErrorMax is how many of a decoder's complaints one message carries. A
// file of three hundred tasks can produce one per task; whoever is reading
// this fixes the first few and the rest come back on the next run, and a
// message nobody can read on a screen is its own kind of refusal.
const typeErrorMax = 10

// unreadable renders a decoder's error for a message.
//
// A LIBRARY'S ERROR STRING IS UNTRUSTED OUTPUT WHENEVER THE LIBRARY QUOTES ITS
// INPUT, and a YAML decoder's does: a value it cannot convert is reported with
// the value in it. So the error of a parse over a -f file carries bytes the
// file chose, and %w would hand them to the terminal from inside the very
// message that was refusing the file -- THE RULE (task/status.go) reached
// through an error path rather than a render path, which is why nobody was
// looking at it. Whoever wraps the next parse error in this package: %w is the
// habit, and it is the bug.
//
// A yaml.TypeError is taken apart rather than neutralized whole, because its
// Errors are the useful half -- each names the line and what was wanted there
// -- and a reader of a three-hundred-task file needs them to find the entry.
// What it does NOT name is the key: the decoder reports the Go type it was
// decoding into, which is the one thing taking the error apart cannot fix.
func unreadable(err error) string {
	var typed *yaml.TypeError
	if !errors.As(err, &typed) || len(typed.Errors) == 0 {
		return task.Safe(err.Error())
	}
	reported, over := typed.Errors, 0
	if len(reported) > typeErrorMax {
		reported, over = reported[:typeErrorMax], len(reported)-typeErrorMax
	}
	lines := make([]string, 0, len(reported)+1)
	for _, line := range reported {
		lines = append(lines, task.Safe(line))
	}
	if over > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", over))
	}
	return strings.Join(lines, "; ")
}

// document reads the one YAML document a file holds.
//
// A second document is refused rather than ignored. A decoder reads the first
// and stops, so a file whose tasks sit after a `---` would be read as the ones
// before it and nothing would say the rest had been skipped -- which is the
// silence an unknown key is refused for.
func document(data []byte, src string) (*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, usagef("%s states nothing", src)
		}
		return nil, usagef("%s does not read as YAML: %s", src, unreadable(err))
	}
	var next yaml.Node
	switch err := dec.Decode(&next); {
	case err == nil:
		return nil, usagef("%s holds more than one YAML document, and only the first would be read: state a list under %s: instead",
			src, tasksKey)
	case !errors.Is(err, io.EOF):
		return nil, usagef("%s does not read as YAML: %s", src, unreadable(err))
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, usagef("%s states nothing", src)
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, usagef("%s is a %s, and a file states its keys as a mapping", src, kindName(root))
	}
	return root, nil
}

// sequence is the entries a list key holds, refusing a key that holds
// something else and one that holds nothing: an empty list is a call that
// would write no event, and a verb that reported success for it would say a
// file had been taken when it had not.
func sequence(list *yaml.Node, src, key, noun string) ([]*yaml.Node, error) {
	if list.Kind != yaml.SequenceNode {
		return nil, usagef("%s: %s: holds a %s rather than a list of %ss", src, key, kindName(list), noun)
	}
	if len(list.Content) == 0 {
		return nil, usagef("%s: %s: holds no %s", src, key, noun)
	}
	return list.Content, nil
}

// readTask reads one task mapping, naming where it is in anything it refuses.
func readTask(n *yaml.Node, where string) (task.Def, error) {
	if err := knownKeys(n, where, taskKeys); err != nil {
		return task.Def{}, err
	}
	// The criteria are checked key by key here rather than left to the decode,
	// so that a misspelling inside the three-hundredth task's second criterion
	// is reported as exactly that.
	if list, declared := mappingKey(n, criteriaKey); declared && list.Kind == yaml.SequenceNode {
		for i, entry := range list.Content {
			if err := knownKeys(entry, fmt.Sprintf("criterion %d of %s", i+1, where), criterionKeys); err != nil {
				return task.Def{}, err
			}
		}
	}
	var def task.Def
	if err := n.Decode(&def); err != nil {
		return task.Def{}, usagef("%s does not read: %s", where, unreadable(err))
	}
	if strings.TrimSpace(def.ID) == "" {
		return task.Def{}, usagef("%s names no id, and a task goes on the board under one", where)
	}
	if strings.TrimSpace(def.Title) == "" {
		return task.Def{}, usagef("%s (%s) states no title", where, task.Safe(def.ID))
	}
	return def, nil
}

// readCriterion reads one criterion mapping.
func readCriterion(n *yaml.Node, where string) (task.Criterion, error) {
	if err := knownKeys(n, where, criterionKeys); err != nil {
		return task.Criterion{}, err
	}
	var c task.Criterion
	if err := n.Decode(&c); err != nil {
		return task.Criterion{}, usagef("%s does not read: %s", where, unreadable(err))
	}
	return c, nil
}

// knownKeys refuses a key the shape does not name, saying where the key is and
// what the keys are.
//
// It is the whole of "an unknown key is refused", and it is checked before
// anything is decoded: a decode of a mapping holding `titel` succeeds with an
// empty title, and the task goes on the board with a field nobody filled in.
func knownKeys(n *yaml.Node, where string, known []string) error {
	if n.Kind != yaml.MappingNode {
		return usagef("%s is a %s, and it states its keys as a mapping", where, kindName(n))
	}
	// A mapping's children alternate key, value; a key is a scalar in every
	// shape this reads, a complex one being a question nothing here asks.
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i]
		if key.Kind != yaml.ScalarNode {
			return usagef("%s holds a key on line %d that is not a name", where, key.Line)
		}
		if !slices.Contains(known, key.Value) {
			return usagef("%s holds the key %s on line %d, which is not one of %s",
				where, task.Shown(key.Value), key.Line, strings.Join(known, ", "))
		}
	}
	return nil
}

// mappingKey is the value a mapping holds under key, and whether it holds one.
func mappingKey(n *yaml.Node, key string) (*yaml.Node, bool) {
	if n.Kind != yaml.MappingNode {
		return nil, false
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Kind == yaml.ScalarNode && n.Content[i].Value == key {
			return n.Content[i+1], true
		}
	}
	return nil, false
}

// kindName names what a node is, for a message about a file shaped a way
// nothing reads. The words are YAML's as a person writing one would say them,
// not the library's constants.
func kindName(n *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		return "mapping"
	case yaml.SequenceNode:
		return "list"
	case yaml.ScalarNode:
		return "value"
	case yaml.AliasNode:
		return "alias"
	case yaml.DocumentNode:
		return "document"
	default:
		return "node"
	}
}
