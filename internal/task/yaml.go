package task

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// This file is everything pitmaster emits as YAML, and the one encoder it goes
// through.
//
// YAML in both directions, with the same key names going out as coming in
// (design, "Input and output"). The settable keys are declared once, on Def and
// Criterion, and both of them are reached from here: `show --spec` emits a Def,
// and the criteria `show` emits carry a Criterion inline. A second declaration
// of those keys beside the first is the defect this would otherwise reintroduce
// -- two shapes that read the same until the day one of them gains a field.
//
// The derived keys are a different matter. `state`, a dependency's `state` and
// a criterion's `answered` are not settable and never were: `add -f` refuses an
// unknown key, so the document `show` writes is not a document it reads back
// (design, "show emits YAML, including derived fields ... so the output does
// not round-trip"). `show --spec` is the subset that does.
//
// `add -f` is the design's name for the verb that reads a definition file, and
// what every mention of it below cites is that contract rather than code this
// package can see. What IS checked here is the property the contract rests on:
// a spec decodes `show`'s own document into Def with unknown keys refused, and
// asserts that the derived keys are what the refusal names.

// Output is the rendering a verb writes, and --output is the one flag that
// chooses one.
//
// Two values and no third. There is no JSON form: a caller that parses YAML
// parses the same document a person reads, and two machine renderings of one
// board are two things to keep in step for nothing.
type Output string

const (
	// OutputText is the rendering a person reads. It is `status`'s default:
	// the flood bar is a picture, not data.
	OutputText Output = "text"

	// OutputYAML is the rendering a caller parses, and `show`'s default.
	OutputYAML Output = "yaml"
)

// yamlIndent is what the emitted documents are indented by: two, which is what
// the design's examples are written in, and what keeps a criterion's keys under
// the dash that introduces it rather than a column further right.
const yamlIndent = 2

// writeYAML is the one encoder every YAML document pitmaster emits goes
// through, and the reason it is one function is THE RULE (status.go).
//
// Every value rendered here comes out of the log, and the log is a branch
// people push to. The text renderings neutralize and bound such a value
// themselves, because a terminal acts on what it is handed. This one must NOT:
// the encoder's own quoting is what makes the document correct, and it is
// stronger than anything a caller could do by hand. A title carrying `: ` and a
// newline comes out as a literal block and parses back as the same string; a
// leading `-`, a trailing space and the words `yes` and `null` come out quoted,
// so they parse back as the text they are; a control character comes out as the
// escape that names it, which makes the document safe for a terminal as well;
// and a title that is not valid UTF-8 comes out as `!!binary`, which says what
// was there and decodes back to it.
//
// Passing a value through Shown or Safe first would undo all of that. Those
// rewrite the value -- escapes expanded, the tail cut at a bound and marked
// with an ellipsis -- so the document would parse back to a string the log does
// not hold, which is a rendering that lies about its own subject in a format
// whose whole purpose is being read by something other than a person.
func writeYAML(w io.Writer, value any) error {
	var doc yaml.Node
	if err := doc.Encode(value); err != nil {
		return fmt.Errorf("writing YAML: %w", err)
	}
	quoteConfusing(&doc)

	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(yamlIndent)
	if err := enc.Encode(&doc); err != nil {
		return fmt.Errorf("writing YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("writing YAML: %w", err)
	}
	if _, err := w.Write(escapeConfusing(out.Bytes())); err != nil {
		return fmt.Errorf("writing YAML: %w", err)
	}
	return nil
}

// THE ONE THING THE ENCODER DOES NOT DO, and the reason writeYAML goes through
// a node tree rather than handing the value straight over.
//
// Every finding before this one was about output being MANGLED: a newline that
// forged a line, an escape that moved the cursor, a value cut in half. This one
// is about the display being a LIE. A title carrying U+202E RIGHT-TO-LEFT
// OVERRIDE -- Trojan Source -- reaches a terminal with its bytes perfectly
// intact and is DRAWN in an order the bytes do not have, so a board can be made
// to show an id, a state or a dependency that is not the one the log holds. It
// leaves no garbage on the line to notice. A reader of the board would never see
// it, and the instinct this guards against is exactly "the bytes are correct, so
// the output is fine": here the bytes being correct is the attack.
//
// Why the gap was here and not in the text renderings. Those neutralize every
// rune unicode.IsPrint rejects (status.go, acted), and IsPrint rejects these --
// it admits only L, M, N, P, S and the ASCII space. The YAML encoder applies
// YAML's OWN notion of printability instead, which admits almost everything
// above U+A0, so it writes U+202E out as an unquoted plain scalar. Verified
// against go.yaml.in/yaml/v3 v3.0.5: `a title<U+202E>reversed` emits as
// `a title<U+202E>reversed`, bare. The four categories IsPrint rejects and
// YAML's printability accepts are Cf, Zl, Zp and Co, and that is the set below
// -- a closed definition rather than a list of the attacks known today.
//
// The fix keeps BOTH properties, which is why it is the one chosen. The scalar
// is forced to double-quoted style and the rune is written `\uXXXX`: a YAML
// parser reads that back as exactly U+202E, so the round-trip is preserved byte
// for byte, while a terminal is shown seven harmless characters instead of one
// it acts on. Nothing else in the string is touched, so a title written in
// Arabic or Hebrew stays readable -- those are letters, which IsPrint accepts,
// and only the explicit controls are escaped.
//
// The two alternatives are rejected, and naming them is part of the rule:
//
//   - Rendering text when stdout is a terminal makes the output depend on
//     whether anybody is watching, so a defect reproduces only when piped --
//     the worst property a renderer can have -- and the design says `show`
//     emits YAML by default, full stop.
//   - Refusing the string loses data the log legitimately holds. A title is
//     free-form; somebody writing Arabic or Hebrew uses these characters
//     correctly, so refusing them would make the tool unusable for them while
//     stopping nothing an attacker cannot work around.

// confusing reports a rune a terminal acts on that YAML's own printability
// admits: the format characters, the line and paragraph separators, and the
// private-use characters, whose appearance is whatever a font says it is.
//
// It is deliberately NOT `!unicode.IsPrint`. That would catch a newline and a
// tab as well, which the encoder already handles correctly and readably -- a
// multi-line title comes out as a literal block -- and forcing those into
// quotes would cost the readability the YAML form is for, buying nothing.
func confusing(r rune) bool { return unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Co) }

// quoteConfusing forces every scalar carrying such a rune into double-quoted
// style, which is the one style in which `\uXXXX` is the rune rather than six
// characters.
//
// Keys as well as values, since every node is walked: a tag key is constrained
// by the decoder, but a mapping key in a document pitmaster emits is not a
// thing to reason about twice.
//
// Style alone does NOT escape the rune -- verified: yaml.v3 writes U+202E
// unescaped inside double quotes, its double-quoted writer escaping only what
// YAML calls unprintable, the BOM, the breaks, `"` and `\`. What the style buys
// is the INVARIANT escapeConfusing needs: after this pass, every such rune left
// in the emitted document is between double quotes.
func quoteConfusing(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && strings.ContainsFunc(n.Value, confusing) {
		n.Style = yaml.DoubleQuotedStyle
	}
	for _, child := range n.Content {
		quoteConfusing(child)
	}
}

// escapeConfusing rewrites each such rune left in the emitted document as the
// escape that names it.
//
// It is sound because of quoteConfusing above: every one of these runes sits
// inside a double-quoted scalar, where `\uXXXX` is its valid spelling, and
// pitmaster emits no comment, anchor or alias that could hold one elsewhere. The
// substitution cannot collide with a title that holds the literal text
// `\u202E`, because the encoder has already written that title's backslash as
// `\\` and only raw runes are matched here.
//
// Most of the set never reaches this function: forced into double quotes, the
// encoder escapes the BOM itself as `\uFEFF`, and the line and paragraph
// separators as `\L` and `\P`. What is left is the bidi overrides and the rest
// of the invisible formatting, which is the half this exists for.
//
// A byte that is not valid UTF-8 is copied through untouched. The encoder emits
// such a string as `!!binary`, so one cannot occur here; copying rather than
// replacing means this function can never be the thing that corrupts a document.
func escapeConfusing(doc []byte) []byte {
	if !bytes.ContainsFunc(doc, confusing) {
		return doc
	}
	var b bytes.Buffer
	b.Grow(len(doc))
	for i := 0; i < len(doc); {
		r, width := utf8.DecodeRune(doc[i:])
		switch {
		case r == utf8.RuneError && width == 1:
			b.WriteByte(doc[i])
		case confusing(r) && r > 0xFFFF:
			fmt.Fprintf(&b, `\U%08X`, r)
		case confusing(r):
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.Write(doc[i : i+width])
		}
		i += width
	}
	return b.Bytes()
}

// MarshalYAML renders a status under the one name every rendering uses.
//
// The zero Status has no stored spelling: it means the log holds events for a
// task that no Added event ever defined, which is a fact about the log rather
// than a state a task reaches (fold.go, Status). Emitting it as an empty scalar
// would hand a caller a key whose value it has to tell from absent and from
// null, so it is named, and named the same thing the status column names it.
//
// It has no UnmarshalYAML beside it on purpose. Nothing reads a status back: it
// is derived, `add -f` refuses the key, and a decoder for it would be the first
// step towards a stored status.
func (s Status) MarshalYAML() (any, error) { return statusText(s), nil }

// Task is one task as `show` emits it: what the task IS, in the key names
// `add -f` reads, and what the log says about where it stands.
//
// The order is the design's -- id, title, state, then the three lists -- so
// that what a reader wants first is on the first lines. The derived facts that
// are not every task's follow, each omitted where it does not apply, with
// `defined` last and never omitted: a row that carries no title and no criteria
// is either a task somebody has not written up or an id somebody's event
// invented, and nothing else here tells those apart.
type Task struct {
	ID    string `yaml:"id"`
	Title string `yaml:"title,omitempty"`

	// State is derived, and it is the field that makes this document one
	// `add -f` refuses.
	State Status `yaml:"state"`

	Tags map[string]string `yaml:"tags,omitempty"`

	Priority int64 `yaml:"priority,omitempty"`

	Dependencies []Dependency `yaml:"dependencies,omitempty"`

	// Conflicts are the tasks this one may not be in progress beside, in
	// Dependency's shape and for its reason: a conflict holds the task while the
	// other's state is in_progress and not otherwise.
	Conflicts []Dependency `yaml:"conflicts,omitempty"`

	Criteria []Obligation `yaml:"criteria,omitempty"`

	Claimant string `yaml:"claimant,omitempty"`

	// Merged reports that the log records a merge of the task's work. The state
	// says so only until somebody takes the task up to accept it or to rework it.
	Merged bool `yaml:"merged,omitempty"`

	// AcceptanceWithdrawn is who took the task's acceptance back and why, where
	// nobody has accepted it since: what is wrong with work that was once called
	// finished.
	AcceptanceWithdrawn *Withdrawal `yaml:"acceptance_withdrawn,omitempty"`

	Forced            bool     `yaml:"forced,omitempty"`
	ForcedOver        []string `yaml:"forced_over,omitempty"`
	BlockedOn         []string `yaml:"blocked_on,omitempty"`
	BlockedByConflict []string `yaml:"blocked_by_conflict,omitempty"`
	InProgressBeside  []string `yaml:"in_progress_beside,omitempty"`
	Defined           bool     `yaml:"defined"`
}

// Dependency is one dependency as `show` emits it: the id `add -f` reads, and
// the state of the task it names.
//
// The state is what the key is for. A dependency is satisfied when the task it
// names is done and by nothing else, so a reader asking why a task is held
// wants the states of the things holding it on the same lines as their ids --
// and a dependency naming a task no definition declares is reported `unadded`
// here, which is the one answer a caller cannot work out from the id.
//
// The id is the spelling the task it names was DEFINED under, and not the one
// the edge was written with. A definition holds its dependencies as somebody
// typed them (def.go, Def.Dependencies), which is the log's business; a caller
// reading this looks the id up on the board, so an edge written `v33` against a
// board holding `V33` would otherwise read as a dependency the board does not
// have. `show --spec` is the other way round and deliberately: it is what the
// log holds, so it carries the spelling written, and it is the document a
// definition is read back from.
type Dependency struct {
	ID    string `yaml:"id"`
	State Status `yaml:"state"`
}

// Obligation is one acceptance criterion as `show` emits it: the criterion's
// own keys, inline, and what the log says about answering it.
//
// Inline, so that `name`, `text` and `command` are declared once, on Criterion,
// and are therefore the same keys `add -f` reads. `obligation`, `answered` and
// `tree` are derived and are what `--spec` leaves out.
type Obligation struct {
	Criterion `yaml:",inline"`

	// Kind is what can settle the criterion -- a command the definition names,
	// or somebody's judgment -- and it is written for every criterion, never
	// omitted.
	//
	// It is derived from the definition, which is why it is here rather than
	// left to a reader noticing that `command` is absent: an absent key is read
	// by nobody, and a caller branching on one branches on a key that may simply
	// not have been written. The word is frozen and is the same in both
	// renderings, as a status is (ObligationKind).
	//
	// What it does NOT say is whether the command ran. That is not knowable
	// here, and the comment on ObligationKind is where the reason is written; a
	// `command` criterion reading `answered: true` is exactly the case somebody
	// has to look at the evidence for, which is `history`'s.
	Kind ObligationKind `yaml:"obligation"`

	// Answered reports that something has been recorded against the criterion
	// since the task was last retracted, which is the question the acceptance gate
	// asks and nothing more: it is true exactly where the gate would take the
	// answer, and of an accepted task where the acceptance rests on one
	// (Board.Answer, folding.settle). It does not report that the answer was good:
	// `exit: 1` answers a criterion as surely as `exit: 0`, the gate is
	// bookkeeping, and what judges an answer is a person (design, "It does not
	// verify a result").
	Answered bool `yaml:"answered"`

	// Tree is the tree the latest result was produced against, where it named
	// one and Answered is true. It is the one part of a result pitmaster
	// understands -- the gate verifies that it resolves -- and it is what makes
	// "the tests passed" falsifiable: a reader can check it out and run the
	// command again.
	//
	// The rest of the result is not here. `data` is never interpreted and is
	// unbounded -- a build's output tail, by the design's own example -- so
	// carrying it would make the verb a person reads most the one that can fill
	// a terminal, for a value a caller gains nothing by parsing. And the board
	// holds only the LATEST answer per criterion (board.go, Board.Answer),
	// while the question a reader means by "why was this accepted?" is answered
	// by the whole series -- the criterion that failed on Monday and passed on
	// Wednesday is the true account, and erasing the Monday is what a log on a
	// branch exists to prevent. A summary of the last answer dressed as the
	// evidence would be the drift this tool exists to end, so the evidence
	// trail is the log's to answer, by a reader over the events.
	Tree string `yaml:"tree,omitempty"`
}

// NewTask builds what `show` emits.
//
// Every id in it is the board's own spelling and none of them is the argument:
// `show t-9` finds `T-9` and answers about `T-9` (Board.Spelling).
func NewTask(b Board, id string) Task {
	def, declared := b.Def(id)
	state := b.State(id)
	t := Task{
		ID:         b.Spelling(id),
		Title:      def.Title,
		State:      b.Status(id),
		Tags:       def.Tags,
		Priority:   def.Priority,
		Claimant:   state.Claimant,
		Merged:     state.Merged,
		Forced:     state.Forced,
		ForcedOver: state.ForcedOver,
		Defined:    declared,

		AcceptanceWithdrawn: state.Withdrawal,
	}
	for _, on := range def.Dependencies {
		t.Dependencies = append(t.Dependencies, Dependency{ID: b.Spelling(on), State: b.Status(on)})
	}
	for _, with := range def.Conflicts {
		t.Conflicts = append(t.Conflicts, Dependency{ID: with, State: b.Status(with)})
	}
	for _, c := range def.Criteria {
		answer, answered := b.Answer(id, c.Name)
		t.Criteria = append(t.Criteria, Obligation{
			Criterion: c,
			Kind:      c.Obligation(),
			Answered:  answered,
			Tree:      answer.Tree,
		})
	}
	// Only where the other tasks are the reason, as the board's rows report it
	// (status.go, newRow): past the start gate an unresolved dependency no
	// longer explains the state, and reporting one there would read as a state
	// the board does not hold.
	if t.State == StatusBlocked {
		t.BlockedOn = spellings(b, b.Unresolved(id))
		t.BlockedByConflict = b.HeldByConflict(id)
	}
	t.InProgressBeside = b.Beside(id)
	return t
}

// spellings is a list of ids as the board holds them, for the lists a reader
// looks up on the board rather than feeds back to a definition.
func spellings(b Board, ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, b.Spelling(id))
	}
	return out
}

// Describe writes one task as `show` emits it.
func Describe(w io.Writer, b Board, id string) error { return writeYAML(w, NewTask(b, id)) }

// WriteSpec writes the settable subset of one task: the keys `add -f` reads,
// and nothing derived.
//
// It is a Def and not a shape of its own, which is the whole point of the
// subset: what comes out is spelled the way what goes in is spelled, because it
// is the same declaration. Its dependencies are therefore the spellings the
// edges were written with and not the board's, which is the one place the two
// documents differ about an id and the reason Dependency says so.
//
// A conflict is in the document of each of its two tasks, and the two fed back
// in one file state it once (define.go, AddEvents). The document of a task on the
// board leaves out one with a removed task: `add` takes no conflict with one, so
// it is not part of what is settable there, and `show` is where it reads. A
// removed task's own document leaves out none: it says what the task was, and one
// dropped from it would be lost, with nothing saying so, wherever it is loaded.
func WriteSpec(w io.Writer, b Board, id string) error {
	def, _ := b.Def(id)
	if b.Status(id) != StatusRemoved {
		def.Conflicts = slices.DeleteFunc(def.Conflicts, func(with string) bool {
			return b.Status(with) == StatusRemoved
		})
	}
	return writeYAML(w, def)
}

// Listing is the board as facts rather than as a picture: every task the log
// holds, in id order, and the counts.
//
// It is flat. The text board groups, because a person reads a page of rows
// under headings and the design says a board may group by any tag; a caller
// does not read a page, and every task here carries its own tags, so a caller
// that wants them by unit, by area or by both groups them itself in one pass
// and is not held to the one grouping a flag chose. Nesting them would also
// mean a caller re-deriving the tags from the group names, or two accounts of
// one fact that disagree the first time --group-by names something else.
type Listing struct {
	// Tasks are every task the log holds, in id order, the ones no definition
	// added and the ones taken off the board included. Losing state quietly is
	// the failure this design refuses everywhere, so a task with events and no
	// definition is a row here with `defined: false`, and a removed one a row
	// with `state: removed`, rather than a row that is not there.
	Tasks []Row `yaml:"tasks"`

	// Totals are the counts, which a caller could add up itself and should not
	// have to. They are a total function of the frozen status set (status.go,
	// Counts.add, which panics rather than leaving one uncounted), so a caller
	// that reads them cannot miscount a status it has not heard of, and one that
	// counted the rows by hand would -- the removed ones among them, which are
	// in `removed` and in no other count.
	Totals Counts `yaml:"totals"`

	// Freshness is how current the board is, and a caller needs it more than a
	// person does: a person who doubts a board runs `pull` and looks again,
	// where a program deciding whether to act on one has only the document in
	// front of it. Its `state` is a frozen word rather than the sentence the
	// text rendering writes, so a caller branches on a value instead of matching
	// prose, and `last_heard` is the commit this copy last heard origin was at,
	// which is the one part of the caveat a caller can act on.
	//
	// It is the log's and not the selection's. `--tag` narrows which tasks this
	// document reports; it does not change how fresh the log behind them is, so
	// `freshness.events` counts the whole log where `totals.tasks` counts what
	// was asked about (status.go, RenderOpts.Freshness).
	Freshness Freshness `yaml:"freshness"`
}

// NewListing builds the board a caller parses.
//
// It takes the options for two of them: the tags the board was narrowed to, and
// the freshness report. A selection is which tasks are being asked about rather
// than how they are laid out, so a caller reading this document is answered
// about the same tasks a person reading the picture is (status.go,
// RenderOpts.Tags); the freshness is the same in both for the opposite reason,
// being about the log rather than about any task in it.
func NewListing(b Board, opts RenderOpts) Listing {
	ids := Selected(b, opts.Tags)
	out := Listing{Tasks: make([]Row, 0, len(ids)), Freshness: opts.Freshness}
	for _, id := range ids {
		row := newRow(b, id)
		out.Tasks = append(out.Tasks, row)
		out.Totals.add(row)
	}
	return out
}
