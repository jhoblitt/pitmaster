package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// This file reads what a `-f` flag is given: the YAML `add` brings tasks into
// existence from, the list `criteria` states whole, and the results `record`
// and `close` write. The keys are the design's, and they are task.Def's and
// task.Result's own, so the same names go out through `show` as come in here.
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
// yaml tags of task.Def, task.Criterion and task.Result -- a field added there
// with a tag this list does not name is refused here, which is the safe
// direction and says the key by name.
var (
	taskKeys      = []string{"id", "title", "tags", "dependencies", "conflicts", priorityKey, "criteria"}
	criterionKeys = []string{"name", "text", "command"}
	resultKeys    = []string{"criterion", "tree", "data"}
)

// The keys that hold a list. A document of tasks states one, or `tasks:` holding
// a sequence of them; a criteria file states `criteria:`, the same key a task
// carries its own criteria under, so a block moves between the two unedited;
// and a results file states `results:`, which is what `record` and `close -f`
// both read.
const (
	tasksKey    = "tasks"
	criteriaKey = "criteria"
	resultsKey  = "results"
)

// priorityKey is the one key of a task that is read here and not by the decoder
// (readPriority).
const priorityKey = "priority"

// taskKey is the key a file may NOT carry: every verb that acts on a task
// names it as a positional argument and -f supplies the rest, so a task named
// in the file as well would be a second answer to a question already settled
// (design, "The verbs"). `add -f` is the one exception, because it creates,
// and there the id is a key of the task rather than a key beside it.
const taskKey = "task"

// readSource reads a file the caller named, or standard input for -.
func readSource(src string, stdin io.Reader) ([]byte, error) {
	if src == "-" {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return nil, fmt.Errorf("reading standard input: %w", err)
		}
		return data, nil
	}
	//nolint:gosec // the path is an argument of this command line, which is the one place a path is allowed to come from
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", src, err)
	}
	return data, nil
}

// statement is the tasks one call states, in the order it states them, and where
// each of them is, in the words a refusal names it by.
type statement struct {
	defs  []task.Def
	where []string
}

// readTasks reads the tasks a file states, over every YAML document in it.
//
// Nothing is written until every entry has been read, so a file whose
// three-hundredth task is malformed puts none of the other two hundred and
// ninety-nine on the board.
func readTasks(src string, stdin io.Reader) (statement, error) {
	data, err := readSource(src, stdin)
	if err != nil {
		return statement{}, err
	}
	docs, err := documents(data, src)
	if err != nil {
		return statement{}, err
	}
	var all statement
	for _, doc := range docs {
		if err := all.read(doc); err != nil {
			return statement{}, err
		}
	}
	return all, nil
}

// read adds the tasks one document states: a mapping that is one task, or
// `tasks:` holding a sequence of them.
func (s *statement) read(doc located) error {
	root, src := doc.root, doc.where
	list, listed := mappingKey(root, tasksKey)
	if !listed {
		return s.add(root, "the task in "+src)
	}
	// The list form holds `tasks:` and nothing else. A file mixing it with a
	// task's own keys is one somebody wrote two ways at once, and taking
	// either half would be taking a guess.
	if err := knownKeys(root, src, []string{tasksKey}); err != nil {
		return err
	}
	entries, err := sequence(list, src, tasksKey, "task")
	if err != nil {
		return err
	}
	for i, entry := range entries {
		if err := s.add(entry, fmt.Sprintf("task %d of %s", i+1, src)); err != nil {
			return err
		}
	}
	return nil
}

// add reads one task mapping and where it is.
func (s *statement) add(n *yaml.Node, where string) error {
	def, err := readTask(n, where)
	if err != nil {
		return err
	}
	s.defs, s.where = append(s.defs, def), append(s.where, where)
	return nil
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
	if keyErr := statesNoTask(root, src, criteriaKey); keyErr != nil {
		return nil, keyErr
	}
	if keyErr := knownKeys(root, src, []string{criteriaKey}); keyErr != nil {
		return nil, keyErr
	}
	list, listed := mappingKey(root, criteriaKey)
	if !listed {
		return nil, rejectionf("%s states no %s: list, and a criteria file is that list", src, criteriaKey)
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

// readResults reads the results a file states: `results:` holding a sequence.
//
// It is ONE reader for both verbs that write a result. `record` writes results
// for a task that stays in progress and `close` accepts, and the design says
// the two differ only in what they do when the last criterion is answered --
// so a second shape for the second verb would be the defect this project keeps
// finding, two accounts of one thing that read alike until the day one of them
// gains a field.
//
// It carries no `task:` key, as a criteria file does not, and the refusal names
// the key and says what to state instead rather than only what is wrong:
// `task:` is what a reader who has seen `add -f`, whose file DOES carry the id,
// reaches for, and "which is not one of results" would leave them to work the
// remedy out.
func readResults(src string, stdin io.Reader) ([]task.Result, error) {
	data, err := readSource(src, stdin)
	if err != nil {
		return nil, err
	}
	root, err := document(data, src)
	if err != nil {
		return nil, err
	}
	if keyErr := statesNoTask(root, src, resultsKey); keyErr != nil {
		return nil, keyErr
	}
	if keyErr := knownKeys(root, src, []string{resultsKey}); keyErr != nil {
		return nil, keyErr
	}
	list, listed := mappingKey(root, resultsKey)
	if !listed {
		return nil, rejectionf("%s states no %s: list, and a results file is that list", src, resultsKey)
	}
	entries, err := sequence(list, src, resultsKey, "result")
	if err != nil {
		return nil, err
	}
	results := make([]task.Result, 0, len(entries))
	for i, entry := range entries {
		r, resErr := readResult(entry, fmt.Sprintf("result %d of %s", i+1, src))
		if resErr != nil {
			return nil, resErr
		}
		results = append(results, r)
	}
	return results, nil
}

// readResult reads one result mapping.
//
// The criterion and the data are required here as well as in the task layer,
// which refuses both with a message naming the task. This one names the entry
// and the file, so a reader of a file holding thirty results knows which one
// to fix, and knows it before a log is read at all. What the task layer alone
// answers is everything that needs the board: a criterion the task does not
// declare, one answered twice in a single act, and a tree the repository does
// not hold.
//
// `data` is checked for being there and for nothing else. It is free-form and
// unbounded by design -- a build's output tail, by the design's own example --
// and it is the widest untrusted surface this tool has; what this layer owes
// it is that it is stored and never interpreted, never rendered, and never
// echoed back (design, "It does not verify a result").
func readResult(n *yaml.Node, where string) (task.Result, error) {
	if err := knownKeys(n, where, resultKeys); err != nil {
		return task.Result{}, err
	}
	var r task.Result
	if err := n.Decode(&r); err != nil {
		return task.Result{}, rejectionf("%s does not read: %s", where, unreadable(err))
	}
	switch {
	case strings.TrimSpace(r.Criterion) == "":
		return task.Result{}, rejectionf("%s names no criterion, and a result answers one of the task's criteria by name", where)
	case len(r.Data) == 0:
		return task.Result{}, rejectionf("%s carries no data: a result may say anything, and it may not say nothing", where)
	}
	return r, nil
}

// statesNoTask refuses a file that names the task the command line already
// named, saying what to do instead rather than only what is wrong.
//
// Taking the file's answer would be worse than refusing: the two can disagree,
// and a file that silently decided which task a result answered would be the
// one input nobody reads twice. Taking the argument's and ignoring the key is
// how a caller learns that pitmaster read half of what it said.
func statesNoTask(root *yaml.Node, src, states string) error {
	if _, named := mappingKey(root, taskKey); !named {
		return nil
	}
	return rejectionf("%s holds the key %s, and the task is the argument rather than a key of the file:"+
		" name it on the command line and state only %s: here", src, task.Shown(taskKey), states)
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

// located is one YAML document of a file, and the words a refusal names it by:
// the file's own name, where it holds one document.
type located struct {
	root  *yaml.Node
	where string
}

// documents reads every YAML document of a file that states tasks.
//
// `---` opens a document as often as it separates two, so one that states nothing
// is nothing: what `show --spec` prints for several tasks may be joined with it
// before, between or after them. Such a document is still counted, a number a
// reader has to find being the one they get by counting.
func documents(data []byte, src string) ([]located, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var docs []located
	for n := 1; ; n++ {
		where := fmt.Sprintf("document %d of %s", n, src)
		var doc yaml.Node
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			if n == 1 {
				where = src
			}
			return nil, rejectionf("%s does not read as YAML: %s", where, unreadable(err))
		}
		if alias := borrowed(&doc, make(map[*yaml.Node]bool)); alias != nil {
			return nil, rejectionf("%s names the anchor %s on line %d, and an anchor of one document is not another's to name",
				where, task.Shown(alias.Value), alias.Line)
		}
		if len(doc.Content) == 1 && !statesNothing(doc.Content[0]) {
			docs = append(docs, located{root: doc.Content[0], where: where})
		}
	}
	switch len(docs) {
	case 0:
		return nil, rejectionf("%s states nothing", src)
	case 1:
		docs[0].where = src
	}
	for _, doc := range docs {
		if err := mapping(doc.root, doc.where); err != nil {
			return nil, err
		}
	}
	return docs, nil
}

// statesNothing reports a document with nothing in it, which reads as a null
// nobody wrote. One somebody wrote, `null` or `~`, is a value like any other.
func statesNothing(root *yaml.Node) bool {
	return root.Kind == yaml.ScalarNode && root.Tag == "!!null" && root.Value == ""
}

// borrowed is the first alias under n that names an anchor its own document does
// not hold ahead of it, and nil where there is none.
//
// An anchor's scope ends with its document. The decoder keeps one set of them for
// a whole file, so it would fill a document in from one it has nothing to do with,
// and the same document would not read in a file of its own.
func borrowed(n *yaml.Node, held map[*yaml.Node]bool) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		if held[n.Alias] {
			return nil
		}
		return n
	}
	if n.Anchor != "" {
		held[n] = true
	}
	for _, child := range n.Content {
		if alias := borrowed(child, held); alias != nil {
			return alias
		}
	}
	return nil
}

// mapping refuses a document that is not one, or that states a key twice.
func mapping(root *yaml.Node, where string) error {
	if root.Kind != yaml.MappingNode {
		return rejectionf("%s is a %s, and a file states its keys as a mapping", where, kindName(root))
	}
	return statedOnce(root, where)
}

// document reads the one YAML document a file of criteria or of results holds.
//
// Such a file is one list about one task, so a second document is refused rather
// than ignored. A decoder reads the first and stops, and nothing would say the
// rest had been skipped -- which is the silence an unknown key is refused for.
func document(data []byte, src string) (*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, rejectionf("%s states nothing", src)
		}
		return nil, rejectionf("%s does not read as YAML: %s", src, unreadable(err))
	}
	var next yaml.Node
	switch err := dec.Decode(&next); {
	case err == nil:
		return nil, rejectionf("%s holds more than one YAML document, and only the first would be read: state the whole list in one", src)
	case !errors.Is(err, io.EOF):
		return nil, rejectionf("%s does not read as YAML: %s", src, unreadable(err))
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, rejectionf("%s states nothing", src)
	}
	root := doc.Content[0]
	if err := mapping(root, src); err != nil {
		return nil, err
	}
	return root, nil
}

// statedOnce refuses a key that any mapping of a file holds twice, however far
// down it is.
//
// YAML allows no such mapping, and the decoder says so of the ones it decodes.
// The keys that hold a list are read off the nodes instead (mappingKey), and there
// the first of two lists would be taken and the second dropped with nothing said,
// which is what two files joined end to end are.
func statedOnce(n *yaml.Node, src string) error {
	if n.Kind == yaml.MappingNode {
		lines := make(map[string]int, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			name := key
			if name.Kind == yaml.AliasNode {
				name = name.Alias
			}
			if name.Kind != yaml.ScalarNode {
				continue
			}
			if first, stated := lines[name.Value]; stated {
				return rejectionf("%s holds the key %s twice, on line %d and again on line %d, where a key is stated once",
					src, task.Shown(name.Value), first, key.Line)
			}
			lines[name.Value] = key.Line
		}
	}
	for _, child := range n.Content {
		if err := statedOnce(child, src); err != nil {
			return err
		}
	}
	return nil
}

// sequence is the entries a list key holds, refusing a key that holds
// something else and one that holds nothing: an empty list is a call that
// would write no event, and a verb that reported success for it would say a
// file had been taken when it had not.
func sequence(list *yaml.Node, src, key, noun string) ([]*yaml.Node, error) {
	if list.Kind != yaml.SequenceNode {
		return nil, rejectionf("%s: %s: holds a %s rather than a list of %ss", src, key, kindName(list), noun)
	}
	if len(list.Content) == 0 {
		return nil, rejectionf("%s: %s: holds no %s", src, key, noun)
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
	priority, err := readPriority(n, where)
	if err != nil {
		return task.Def{}, err
	}
	var def task.Def
	if err := n.Decode(&def); err != nil {
		return task.Def{}, rejectionf("%s does not read: %s", where, unreadable(err))
	}
	def.Priority = priority
	if strings.TrimSpace(def.ID) == "" {
		return task.Def{}, rejectionf("%s names no id, and a task goes on the board under one", where)
	}
	if strings.TrimSpace(def.Title) == "" {
		return task.Def{}, rejectionf("%s (%s) states no title", where, task.Safe(def.ID))
	}
	return def, nil
}

// readPriority reads the priority a task mapping states, and 0 where it states
// none.
//
// The decoder is not asked. It takes a fraction for the whole number under it and
// a key with no value for 0, and neither is what somebody wrote.
func readPriority(n *yaml.Node, where string) (int64, error) {
	value, stated := mappingKey(n, priorityKey)
	if !stated {
		return 0, nil
	}
	if value.Kind == yaml.AliasNode {
		value = value.Alias
	}
	if value.Kind != yaml.ScalarNode {
		return 0, rejectionf("%s states a %s for its %s, and it is a whole number", where, kindName(value), priorityKey)
	}
	// A quoted number is text, which every other reader of the file takes it for.
	if value.ShortTag() == "!!str" {
		return 0, rejectionf("%s states the text %s for its %s, and it is a whole number", where, task.Shown(value.Value), priorityKey)
	}
	priority, err := task.ParsePriority(value.Value)
	if err != nil {
		return 0, rejectionf("%s: %w", where, err)
	}
	return priority, nil
}

// readCriterion reads one criterion mapping.
func readCriterion(n *yaml.Node, where string) (task.Criterion, error) {
	if err := knownKeys(n, where, criterionKeys); err != nil {
		return task.Criterion{}, err
	}
	var c task.Criterion
	if err := n.Decode(&c); err != nil {
		return task.Criterion{}, rejectionf("%s does not read: %s", where, unreadable(err))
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
		return rejectionf("%s is a %s, and it states its keys as a mapping", where, kindName(n))
	}
	// A mapping's children alternate key, value; a key is a scalar in every
	// shape this reads, a complex one being a question nothing here asks.
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i]
		if key.Kind != yaml.ScalarNode {
			return rejectionf("%s holds a key on line %d that is not a name", where, key.Line)
		}
		if !slices.Contains(known, key.Value) {
			return rejectionf("%s holds the key %s on line %d, which is not one of %s",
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
