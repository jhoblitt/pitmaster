package task

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// This file is the board's dependency graph, written in a graph language.
//
// It answers the one question no other rendering answers. The board reports
// what holds each task a row at a time -- `waits on db-schema` -- and a reader
// assembling twelve of those rows into a picture is doing by hand what a
// renderer does in a second. `show` goes one edge deep from one task. Neither
// of them says what a chain looks like.
//
// It is derived from the log and from nothing else. An earlier design read a
// repository's plan files for the edges and this rendering replaced a generator
// that drew them; both are gone (design, "Considered and rejected"). Nothing
// here parses anything: the edges are Def.Dependencies as the fold left them.
//
// The conflicts are drawn in the same picture and never as the same line. An
// arrow says what goes first, and two tasks that conflict have no first.

// GraphLanguage is the language a dependency graph is written in.
//
// It is deliberately NOT an Output. `yaml` and `text` are two renderings of one
// document and one flag chooses between them (yaml.go, Output); Mermaid and DOT
// are two languages, each with its own grammar and its own renderer, and
// neither is a reading of the board a caller parses. Overloading --output
// would also overload PITMASTER_OUTPUT, the one environment key every
// rendering verb reads, so a caller that set it once -- which the guide's
// advice to parse YAML encourages -- would be choosing this verb's language by
// accident.
type GraphLanguage string

const (
	// GraphMermaid is the default, because it is the one that renders where
	// this output goes: a fenced block on the forge, in an issue, in a plan
	// file, in any Markdown viewer, with nothing installed. DOT draws better
	// and needs Graphviz.
	GraphMermaid GraphLanguage = "mermaid"

	// GraphDOT is Graphviz's language, for a board big enough to want
	// Graphviz's layout.
	GraphDOT GraphLanguage = "dot"
)

// WriteGraph writes the board's dependency graph, in the language named.
//
// Everything goes through one bufio.Writer, as the board's rendering does,
// whose first write error is sticky and is what Flush reports.
func WriteGraph(w io.Writer, b Board, lang GraphLanguage) error {
	write, ok := graphWriters[lang]
	if !ok {
		return fmt.Errorf("no graph language is called %q; it is %q or %q", lang, GraphMermaid, GraphDOT)
	}
	out := bufio.NewWriter(w)
	write(out, newGraph(b))
	return out.Flush()
}

// graphWriters is the one place a language is matched to the function that
// writes it, so that adding a third cannot be half done: WriteGraph refuses
// every language this map does not hold.
var graphWriters = map[GraphLanguage]func(io.Writer, graph){
	GraphMermaid: writeMermaid,
	GraphDOT:     writeDOT,
}

// graph is the board as both languages need it, built once.
//
// The two writers share it so that they cannot come to draw two different
// pictures of one log -- the reason the board's two renderings share Row
// (status.go). What differs between them is grammar and nothing else.
type graph struct {
	// Nodes are every task in the picture, in the board's order.
	Nodes []graphNode

	// Edges are the dependencies, in the order the nodes hold them.
	Edges []graphEdge

	// Conflicts are the pairs of nodes that may not be in progress together,
	// each once, from the node that comes first in the picture.
	Conflicts []graphEdge

	// Loops are the dependency cycles the board is holding, once each, each
	// naming its tasks in order with the first repeated at the end
	// (board.go, Loop) -- by the NODES' refs, not by their ids.
	//
	// A loop is reported in a comment, and a comment is the one place in either
	// document where an escaper is the wrong answer: what a comment may contain
	// is a question about that language's comment syntax rather than about its
	// label syntax, and an escaped value in a stripped comment is unreadable
	// prose that nothing renders. Refs are this program's own bytes, so the
	// comment carries nothing from outside it and the question does not arise.
	// The ids are in the node lines below, escaped once, where a reader who
	// wants them looks them up.
	Loops [][]string
}

// graphNode is one task as a node.
type graphNode struct {
	// Ref is what the node is called in the document, and it is generated --
	// `n0`, `n1` -- rather than being the task's id.
	//
	// A task id may hold a quote, a bracket, an ampersand or an arrow: the
	// decoder refuses only a non-printable one, whitespace and the separator a
	// refusal's name is cut on (def.go, ValidID). Neither language's node-id
	// position can be escaped reliably, so the id does not go there at all.
	// One generated ref is one code path that is safe for every id, rather than
	// two paths of which the rare one is the untested one.
	Ref string

	// Label is what the node reads as: the task's id, then the state the board
	// reports for it.
	Label string
}

// graphEdge is one line, named by the nodes' refs: a dependency, from the task
// that waits to the task it waits on, or a conflict, whose ends are in no order.
type graphEdge struct{ From, To string }

// newGraph builds the picture from the board.
func newGraph(b Board) graph {
	ids := graphIDs(b)
	refs := make(map[string]string, len(ids))
	g := graph{Nodes: make([]graphNode, 0, len(ids))}
	for i, id := range ids {
		ref := fmt.Sprintf("n%d", i)
		refs[NormalizeID(id)] = ref
		g.Nodes = append(g.Nodes, graphNode{Ref: ref, Label: graphLabel(b, id)})
	}
	for _, id := range ids {
		def, _ := b.Def(id)
		for _, on := range def.Dependencies {
			if b.Status(on) == StatusRemoved {
				continue
			}
			g.Edges = append(g.Edges, graphEdge{From: refs[NormalizeID(id)], To: refs[NormalizeID(on)]})
		}
		for _, with := range def.Conflicts {
			// Both definitions hold the conflict, so the first of the two draws
			// it. A removed task is no node and has no ref.
			if to, drawn := refs[NormalizeID(with)]; drawn && NormalizeID(id) < NormalizeID(with) {
				g.Conflicts = append(g.Conflicts, graphEdge{From: refs[NormalizeID(id)], To: to})
			}
		}
	}
	for _, loop := range graphLoops(b) {
		// Every task in a loop is one the board declares and nobody removed --
		// successors filters on both, and Loop walks successors -- so every one
		// of them is a node and has a ref.
		refd := make([]string, 0, len(loop))
		for _, id := range loop {
			refd = append(refd, refs[NormalizeID(id)])
		}
		g.Loops = append(g.Loops, refd)
	}
	return g
}

// graphIDs is every task in the picture: the ones the board holds, and the ones
// only a dependency names.
//
// The second set matters more than its rarity suggests. An edge to an id no
// definition declares is refused where it is written (board.go, declared), so
// one reaches a board only through a log written by something other than these
// verbs -- and it is exactly the edge that can never open, which holds its task
// for ever. A picture that dropped it would show that task waiting on nothing.
//
// A removed task is in neither set, and no edge to or from one is drawn: the
// picture is of the work there is, and nothing on the board waits on a removed
// task (gate.go, Remove, Restore).
//
// The order is the board's, which is the comparison form's, so two readings of
// one log draw the same document byte for byte.
func graphIDs(b Board) []string {
	held := b.OnBoard()
	spelled := make(map[string]string, len(held))
	for _, id := range held {
		spelled[NormalizeID(id)] = id
	}
	for _, id := range held {
		def, _ := b.Def(id)
		for _, on := range def.Dependencies {
			if _, known := spelled[NormalizeID(on)]; !known && b.Status(on) != StatusRemoved {
				// Spelling hands back the id as asked when the board holds
				// nothing at all for it, which is the only answer there is.
				spelled[NormalizeID(on)] = b.Spelling(on)
			}
		}
	}
	out := make([]string, 0, len(spelled))
	for _, key := range slices.Sorted(maps.Keys(spelled)) {
		out = append(out, spelled[key])
	}
	return out
}

// graphLabel is what a node reads as.
//
// The state is in it because an edge is not readable without one: an edge out
// of a task that is `done` holds nothing, and a reader who opens a dependency
// graph is asking what can be started next. It is the board's own status,
// spelled with the board's own word -- the string `status` prints in its state
// column -- and never a second vocabulary for it.
//
// A COLOR was the alternative, and it is what both languages are usually asked
// for. It was rejected twice over: a color is a second vocabulary that has to
// be kept in step with the statuses by hand, in two grammars, with nothing a
// compiler checks; and it is the one part of the document that would have to be
// written differently for each language, which is how the two come to disagree.
// A word reads the same in every viewer and in every theme.
//
// What the label does NOT carry is the title, and that is a rule rather than an
// omission: the id and the state are the constrained half of THE RULE
// (status.go), printable by construction, while a title, a criterion's text and
// a reason are the free-form half -- and a graph language whose labels render as
// HTML is not a place to put a value somebody else wrote. Whoever adds a title
// here is taking on a per-language escaper that nothing else in this program
// needs.
func graphLabel(b Board, id string) string {
	label := id + ": " + statusText(b.Status(id))
	// The board's own phrase for a task its log holds events about and no
	// definition added (status.go, note). An id the board holds nothing for at
	// all needs no phrase: `unadded` is what says so.
	if b.Has(id) && !b.Declares(id) {
		label += ", no definition"
	}
	return label
}

// graphLoops is every dependency cycle the board holds, once each.
//
// A cycle is drawn rather than refused, because that is what the board does
// with one. Writing an edge that closes a loop is refused (board.go, cycles),
// so a loop reaches a board only through a log written by something else, and
// the fold then holds every task in it at `blocked` rather than failing -- a
// board pitmaster cannot render is a board nobody can repair. This rendering is
// the one where the loop is visible, and it is named in a comment as well, for a
// reader who has the document and not the picture.
//
// Loop answers from one task and the answer covers several, so each loop it
// reports marks its own tasks seen: the same two-task loop asked about from both
// ends is one line, not two.
func graphLoops(b Board) [][]string {
	var loops [][]string
	seen := make(map[string]bool)
	for _, id := range b.Cycles() {
		if seen[NormalizeID(id)] {
			continue
		}
		seen[NormalizeID(id)] = true
		loop := b.Loop(id)
		if len(loop) == 0 {
			continue
		}
		for _, on := range loop {
			seen[NormalizeID(on)] = true
		}
		loops = append(loops, loop)
	}
	return loops
}

// The sentences every document carries, whatever language it is written in.
//
// The direction of an arrow is stated in the document rather than left to a
// convention, because both conventions are in use and a reader who takes the
// wrong one reads the whole picture backwards. The cycle line is joined by the
// write-time refusal's own arrow (board.go, cycleArrow), so that the loop a
// push was refused for and the loop a picture shows read alike.
const (
	graphArrowNote    = "an arrow points from a task to what it waits on"
	graphConflictNote = "a broken line with no arrow joins two tasks that may not be in progress together"
	graphEmptyNote    = "the board holds no task"
	graphLoopNote     = "a dependency cycle, which no node in it can leave: "
)

// graphNotes is the comment lines a document opens with: what it holds, how to
// read its lines, and every cycle. The conflicts are counted and explained only
// where one is drawn, a note about a line that is not there being one to look
// for.
//
// EVERY BYTE THIS RETURNS IS THIS PROGRAM'S OWN. The counts are integers, the
// sentences are constants, and a loop is named by its nodes' refs (graph.Loops).
// Nothing a comment carries goes through an escaper, because nothing a comment
// carries came from outside this process.
func graphNotes(g graph) []string {
	held := fmt.Sprintf("pitmaster: %s, %s",
		counted(len(g.Nodes), "task", "tasks"), counted(len(g.Edges), "dependency", "dependencies"))
	if len(g.Conflicts) > 0 {
		held += ", " + counted(len(g.Conflicts), "conflict", "conflicts")
	}
	notes := []string{held}
	if len(g.Nodes) == 0 {
		return append(notes, graphEmptyNote)
	}
	notes = append(notes, graphArrowNote)
	if len(g.Conflicts) > 0 {
		notes = append(notes, graphConflictNote)
	}
	for _, loop := range g.Loops {
		notes = append(notes, graphLoopNote+strings.Join(loop, cycleArrow))
	}
	return notes
}

// writeMermaid writes the graph as a Mermaid flowchart.
//
// Top-down, because a dependency graph is read as a descent from what is
// waiting to what is waited on, and because that is the direction the arrow note
// describes.
func writeMermaid(out io.Writer, g graph) {
	fmt.Fprintln(out, "flowchart TD")
	for _, note := range graphNotes(g) {
		fmt.Fprintf(out, "  %%%% %s\n", note)
	}
	for _, node := range g.Nodes {
		// The quotes are written here rather than by %q, which escapes for Go:
		// it would double the backslashes mermaidText has already answered for
		// and leave a reader of the picture looking at them.
		fmt.Fprintf(out, "  %s[\"%s\"]\n", node.Ref, mermaidText(node.Label))
	}
	for _, edge := range g.Edges {
		fmt.Fprintf(out, "  %s --> %s\n", edge.From, edge.To)
	}
	for _, edge := range g.Conflicts {
		fmt.Fprintf(out, "  %s -.- %s\n", edge.From, edge.To)
	}
}

// writeDOT writes the graph as Graphviz DOT.
func writeDOT(out io.Writer, g graph) {
	fmt.Fprintln(out, "digraph pitmaster {")
	for _, note := range graphNotes(g) {
		fmt.Fprintf(out, "  // %s\n", note)
	}
	fmt.Fprintln(out, "  rankdir=TB;")
	for _, node := range g.Nodes {
		// As in writeMermaid, and for its reason.
		fmt.Fprintf(out, "  %s [label=\"%s\"];\n", node.Ref, dotText(node.Label))
	}
	for _, edge := range g.Edges {
		fmt.Fprintf(out, "  %s -> %s;\n", edge.From, edge.To)
	}
	for _, edge := range g.Conflicts {
		// constraint=false keeps a conflict from ranking one task above the
		// other, which is how this layout says that one waits.
		fmt.Fprintf(out, "  %s -> %s [dir=none, style=dashed, constraint=false];\n", edge.From, edge.To)
	}
	fmt.Fprintln(out, "}")
}

// ONE ESCAPER PER LANGUAGE, APPLIED WHERE THE VALUE IS EMITTED. Read this
// before adding a third language, a node shape, or anything else to a label.
//
// This program now writes FOUR languages, and a value that is safe in one is a
// payload in the next:
//
//   - a terminal, whose metacharacters are the control bytes and the escape
//     sequences -- Safe and Shown (status.go, THE RULE);
//   - YAML, whose encoder does the whole job and must not be handed a value
//     anything else has touched (yaml.go, writeYAML), with quoteConfusing and
//     escapeConfusing for the one class it leaves;
//   - Mermaid, below;
//   - Graphviz DOT, below.
//
// None of those four escapers is any of the others, and Safe is not a
// substitute for any of them: it answers what a TERMINAL acts on, which has
// almost nothing in common with what a diagram language acts on. A value
// reaching a document therefore passes Safe for the terminal's class and the
// bound, and then the escaper of the language it is going into -- in that
// order, because bounding after escaping could cut a `&quot;` in half, where
// bounding first cannot.
//
// What reaches a label today is an id and a status (graphLabel): a status is
// one of a frozen set, and an id is printable, whitespace-free and free of a
// colon, and NOTHING ELSE (def.go, ValidID). An id may hold every
// metacharacter both languages below have. It comes out of the log, which is a
// branch people push to, so it is squarely inside the rule that data from
// outside this process is untrusted -- and a title or a criterion's text,
// which is free-form, would be further inside it still, which is why
// graphLabel carries neither.

// mermaidText renders a label for a Mermaid node.
//
// Mermaid acts on two sets of characters in label text and this answers both.
// The HTML set, because a label renders as HTML and because `"` is what ends
// the quoted text this is written into: `&`, `<`, `>`, `"`, by their HTML
// names. Mermaid's OWN set, by its own numeric entity codes: `%`, because `%%`
// opens a comment and `%%{...}%%` a directive; `#`, because `#NN;` is that
// entity code and an unescaped `#` would open one; and the braces, because they
// carry structure where Mermaid reads them unquoted.
//
// A viewer that resolves neither spelling shows the escape, which is ugly for
// an id nobody should have, and is never a broken document, a label that
// escapes its node, or a directive this program did not write.
//
// One pass, which is what makes the escapes it writes safe from each other: the
// `&` of an `&amp;` and the `#` of a `#37;` are output, and Replacer does not
// rescan its output.
func mermaidText(s string) string { return mermaidEscape.Replace(Safe(s)) }

var mermaidEscape = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
	"#", "#35;",
	"%", "#37;",
	"{", "#123;",
	"}", "#125;",
)

// dotText renders a label for a DOT quoted string.
//
// Two characters, and the list is short because of what writeDOT emits rather
// than because DOT is simple. Inside a quoted label, `"` ends it and `\` opens
// an escape -- DOT reads `\N`, `\G`, `\L`, `\l` and `\n` as substitutions --
// and doubling the backslash neutralizes every one of them. That is also the
// whole of why this is one pass: a second would undo the doubling.
//
// Checked against Graphviz 14.1.4 rather than assumed: in a QUOTED label with
// no shape set, `<`, `>`, `{`, `}`, `|`, `%`, `#` and `/* */` are literal text,
// and the SVG writer escapes them on the way out. TWO THINGS WOULD CHANGE THAT,
// and both are things this writer would have to start emitting:
//
//   - `shape=record`, which reads `{`, `}` and `|` as cells. Graphviz refuses
//     the whole document on a malformed one -- "bad label format" -- so an id
//     holding a brace would stop the picture rather than skew it.
//   - an HTML-like label, `label=<...>` unquoted, which reads the value as
//     markup: "mismatched tag", for the same whole document.
//
// Either one needs its own escaping for its own set, added here, with its own
// spec.
func dotText(s string) string { return dotEscape.Replace(Safe(s)) }

var dotEscape = strings.NewReplacer(
	`\`, `\\`,
	`"`, `\"`,
)
