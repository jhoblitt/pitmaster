package task

// markdownBoldField is the first dialect: definitions are Markdown headings
// and their fields are bold-labeled Markdown list items, which is how the
// first consumer's plans were already written for human readers.
//
// None of what follows is pitmaster's: it is one repository's conventions,
// reached only through the Grammar interface, and a second repository with a
// different dialect is a second implementation rather than a change to
// LoadDefs.
//
// Every rule here was measured against 263 real dependency lines, and the one
// that matters most is the safety rule in Blockers: a rationale tail naming an
// id the head does not flags the line instead of narrowing it. 35 of those 263
// lines name a prerequisite only in their rationale, and parsing the head
// alone would drop an edge that nothing downstream could reveal.

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The dialect's fixed vocabulary. The field label and the id spelling are
// configuration, because they differ between repositories; these words are
// the dialect itself.
const (
	// nothingWord is a declaration that names no prerequisite.
	nothingWord = "nothing"

	// everyTask is the quantifier a phase gate declares: every other task.
	// It is carried through as a blocker and expanded where the whole task
	// set is known.
	everyTask = "*"

	// mergedWord after an id asks for ReleaseMerged instead of ReleaseDone.
	mergedWord = "merged"

	// rangeWord joins a range's endpoints.
	rangeWord = "to"
)

// headingRe matches an ATX heading and captures its level and its text.
var headingRe = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)

// listItemRe matches the start of a Markdown list item, which is where one
// field's text stops and the next item's begins.
var listItemRe = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s`)

// fenceRe matches a fenced code block's delimiter. Fenced content is skipped
// entirely: a plan file's code and YAML samples hold `#` comments, and read as
// Markdown they would close the definition they sit in or, worse, open one.
var fenceRe = regexp.MustCompile("^\\s*(```+|~~~+)")

// sentenceBreakRe matches the end of a sentence: terminal punctuation
// followed by space or by the end of the text. The trailing space matters --
// a release number such as 19.2.7 is not a sentence break.
var sentenceBreakRe = regexp.MustCompile(`[.!?](?:\s|$)`)

// connectiveRe matches the words a rationale starts with. Measured: these
// nine, plus `;`, `:`, `(` and a sentence break, are where the first
// consumer's lines stop naming ids and start explaining themselves.
var connectiveRe = regexp.MustCompile(`(?i)\b(?:which|whose|since|because|so|as|for|after|once)\b`)

// rationaleMarks are the punctuation marks a rationale can start at.
const rationaleMarks = ";:("

// boldMark opens a bold field, and so ends the field before it.
const boldMark = "**"

type markdownBoldField struct {
	// marker is the field as it appears in the text, label and all.
	marker string

	// idExact matches a whole id; idFind finds one inside prose.
	idExact *regexp.Regexp
	idFind  *regexp.Regexp
}

// newMarkdownBoldField builds the dialect from a repository's config.
func newMarkdownBoldField(cfg GrammarConfig) (Grammar, error) {
	if strings.TrimSpace(cfg.Field) == "" {
		return nil, errors.New("grammar.field names no field for a dependency declaration")
	}
	exact, find, err := idPattern(cfg.ID)
	if err != nil {
		return nil, err
	}
	return &markdownBoldField{
		marker:  boldMark + cfg.Field + boldMark,
		idExact: exact,
		idFind:  find,
	}, nil
}

// Read reads one Markdown file into the definitions it declares.
//
// A definition is a heading whose text is an id and a title, with at most one
// word of label before the id -- `### Task WP-22: the selection in Go`. Every
// other heading is prose, not a finding: a plan file is mostly prose, and
// reporting each of its section headings would bury the findings that matter.
//
// The consequence worth knowing is that a heading whose id the configured
// pattern cannot spell is indistinguishable from prose, and so is skipped in
// silence. That is why GrammarConfig.ID says the pattern must spell every id
// the repository uses, and why reconciliation -- a later task -- compares the
// definitions against the plan's headings rather than trusting this count.
func (m *markdownBoldField) Read(src Source) ([]Declared, []Finding) {
	lines := strings.Split(string(src.Data), "\n")
	unit := unitOf(src.Path)

	var declared []Declared
	// open is the definition whose body is being collected, depth is its
	// heading level, and body holds the indices of its lines.
	var open *Declared
	var depth int
	var body []int

	closeOpen := func() {
		if open == nil {
			return
		}
		open.Dep, open.DepLine, open.HasDep = m.declaration(lines, body)
		declared = append(declared, *open)
		open, depth, body = nil, 0, nil
	}

	// fence is the delimiter of the code block being skipped, or empty.
	fence := ""

	for i, line := range lines {
		if marker := fenceMarker(line); marker != "" {
			if fence == "" {
				fence = marker
			} else if strings.HasPrefix(marker, fence) {
				// A closing fence is the same character, at least as long.
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		head := headingRe.FindStringSubmatch(line)
		if head == nil {
			if open != nil {
				body = append(body, i)
			}
			continue
		}
		level, text := len(head[1]), strings.TrimSpace(head[2])
		if open != nil {
			if level > depth {
				// A heading nested under a definition is part of it.
				body = append(body, i)
				continue
			}
			closeOpen()
		}
		id, title, ok := m.definition(text)
		if !ok {
			continue
		}
		open = &Declared{
			Def:         Def{ID: id, Title: title, Unit: unit, Heading: text},
			Path:        src.Path,
			HeadingLine: i + 1,
		}
		depth = level
	}
	closeOpen()

	// Read reports nothing of its own: a heading it does not recognize is
	// prose, and a definition carrying no declaration is Blockers' finding to
	// make, since that is where what the declaration means is decided.
	return declared, nil
}

// definition reads a heading's text as an id and a title. The label before
// the id is at most one word, which is what keeps a section heading such as
// `# Phase 2 unit T: gate tooling` from reading as a definition of T.
func (m *markdownBoldField) definition(text string) (id, title string, ok bool) {
	before, after, found := strings.Cut(text, ":")
	if !found {
		return "", "", false
	}
	words := strings.Fields(before)
	if len(words) == 0 || len(words) > 2 {
		return "", "", false
	}
	id = words[len(words)-1]
	if !m.idExact.MatchString(id) {
		return "", "", false
	}
	return id, strings.TrimSpace(after), true
}

// declaration finds the dependency field in a definition's body and returns
// its text with continuation lines joined, which is what makes a wrapped
// declaration readable: 92 of the first consumer's 263 lines wrap, and a
// parser reading one physical line sees only part of each.
//
// The text ends at the next bold field. 254 of those 263 lines carry another
// one after the dependency list, so a parser running to end of line reads the
// next field's prose as part of the declaration.
func (m *markdownBoldField) declaration(lines []string, body []int) (text string, line int, ok bool) {
	for n, i := range body {
		start := strings.Index(lines[i], m.marker)
		if start < 0 {
			continue
		}
		var joined strings.Builder
		joined.WriteString(lines[i][start+len(m.marker):])
		prev := i
		for _, j := range body[n+1:] {
			// A gap in the body means a fenced block was skipped, and a
			// declaration does not continue across one.
			if j != prev+1 {
				break
			}
			next := lines[j]
			if strings.TrimSpace(next) == "" || listItemRe.MatchString(next) || headingRe.MatchString(next) {
				break
			}
			joined.WriteString(" " + strings.TrimSpace(next))
			prev = j
		}
		text = joined.String()
		if end := strings.Index(text, boldMark); end >= 0 {
			text = text[:end]
		}
		return strings.TrimSpace(text), i + 1, true
	}
	return "", 0, false
}

// unitOf reads a definition's unit from its file's name: the base name up to
// its first hyphen. The unit therefore comes from where the definition lives
// and never from the id's prefix, which is wrong for the first consumer
// today -- its `T` unit file defines `WP-22`.
func unitOf(p string) string {
	base := strings.TrimSuffix(path.Base(p), path.Ext(p))
	if unit, _, found := strings.Cut(base, "-"); found {
		return unit
	}
	return base
}

// Blockers reads one declaration into blockers.
//
// The order of the work is what makes it safe. The rationale is cut off and
// the head parsed; the head's ids are expanded, which is what tells us every
// id the line names; and only then is the discarded tail checked. A tail
// naming an id the head does not yields a flag and NO blockers, because an
// edge dropped in silence is worse than a line a human has to read.
func (m *markdownBoldField) Blockers(dec Declared, defs map[string]Def) ([]Blocker, []Finding) {
	loc := at(dec.Path, dec.DepLine)
	if !dec.HasDep {
		return nil, []Finding{{
			Kind: FindingFlagged,
			Task: dec.Def.ID,
			Loc:  at(dec.Path, dec.HeadingLine),
			Msg:  fmt.Sprintf("the definition carries no %s field, so its prerequisites are unknown", m.marker),
		}}
	}

	head, tail := cutRationale(dec.Dep)
	refs, ok := m.parseHead(head)
	if !ok {
		return nil, []Finding{{
			Kind: FindingUnparsed,
			Task: dec.Def.ID,
			Loc:  loc,
			Msg:  fmt.Sprintf("the declaration %q does not read as a list of task ids", strings.TrimSpace(dec.Dep)),
		}}
	}

	blockers, named, findings, ok := m.resolve(dec, refs, defs, loc)
	if !ok {
		return nil, findings
	}
	if unseen := m.unseenIn(tail, named); len(unseen) > 0 {
		return nil, []Finding{{
			Kind: FindingFlagged,
			Task: dec.Def.ID,
			Loc:  loc,
			Msg: fmt.Sprintf("the rationale of %q names %s, which the list before it does not; confirm whether %s",
				strings.TrimSpace(dec.Dep), strings.Join(unseen, ", "), prerequisitePhrase(unseen)),
		}}
	}
	return blockers, findings
}

// resolve turns the head's references into blockers, and reports every id the
// line names so that the rationale can be checked against it. An unknown
// prerequisite keeps its blocker: a blocker whose task has no definition is
// unresolved, which holds the task, where dropping it would release it.
func (m *markdownBoldField) resolve(dec Declared, refs []ref, defs map[string]Def, loc string) (blockers []Blocker, named map[string]bool, findings []Finding, ok bool) {
	named = make(map[string]bool, len(refs))
	unknown := func(id, why string) {
		findings = append(findings, Finding{
			Kind: FindingUnknown, Task: dec.Def.ID, Loc: loc,
			Msg: fmt.Sprintf("the prerequisite %s %s", id, why),
		})
	}
	add := func(id string, rel Release) {
		blockers = append(blockers, Blocker{Task: id, On: OpClaim, Rel: rel})
	}

	for _, r := range refs {
		switch {
		case r.all:
			named[everyTask] = true
			add(everyTask, r.rel)
		case r.to == "":
			named[r.from] = true
			if _, defined := defs[r.from]; !defined {
				unknown(r.from, "names a task no definition declares")
			}
			add(r.from, r.rel)
		default:
			named[r.from], named[r.to] = true, true
			ids, expandable := expandRange(r.from, r.to, defs)
			if !expandable {
				findings = append(findings, Finding{
					Kind: FindingUnparsed, Task: dec.Def.ID, Loc: loc,
					Msg: fmt.Sprintf("the range %s %s %s does not read as one numbering", r.from, rangeWord, r.to),
				})
				return nil, nil, findings, false
			}
			if len(ids) == 0 {
				unknown(r.from+" "+rangeWord+" "+r.to, "expands to no task any definition declares")
			}
			for _, id := range ids {
				named[id] = true
				add(id, r.rel)
			}
			for _, endpoint := range []string{r.from, r.to} {
				if _, defined := defs[endpoint]; !defined {
					unknown(endpoint, "bounds a range and names a task no definition declares")
				}
			}
		}
	}
	return blockers, named, findings, true
}

// unseenIn reports every id the rationale names that the list before it does
// not. This is the safety rule, and it is the one thing in this file that
// must not be relaxed to make a corpus parse: see the package comment above.
func (m *markdownBoldField) unseenIn(tail string, named map[string]bool) []string {
	var unseen []string
	for _, found := range m.idFind.FindAllString(tail, -1) {
		if !named[found] && !slices.Contains(unseen, found) {
			unseen = append(unseen, found)
		}
	}
	return unseen
}

// prerequisitePhrase closes a flagged finding's message, which is read by
// whoever has to settle the line, so it reads as a sentence either way.
func prerequisitePhrase(ids []string) string {
	if len(ids) == 1 {
		return "it is a prerequisite"
	}
	return "they are prerequisites"
}

// ref is one reference a declaration's head makes: a task, a range of tasks,
// or every task.
type ref struct {
	all  bool
	from string

	// to is the far end of a range, and empty when from stands alone.
	to  string
	rel Release
}

// cutRationale splits a declaration into the ids it names and the prose that
// explains them. The prose is discarded -- that is what makes these lines
// readable as written, since the reason a dependency exists is the most
// useful thing on the line -- and Blockers checks what was discarded.
func cutRationale(body string) (head, tail string) {
	cut := len(body)
	if i := strings.IndexAny(body, rationaleMarks); i >= 0 && i < cut {
		cut = i
	}
	if loc := sentenceBreakRe.FindStringIndex(body); len(loc) > 0 && loc[0] < cut {
		cut = loc[0]
	}
	if loc := connectiveRe.FindStringIndex(body); len(loc) > 0 && loc[0] < cut {
		cut = loc[0]
	}
	return body[:cut], body[cut:]
}

// separatorRe splits a head into its elements. A comma and the word `and`
// both separate, which is how the lines are written.
var separatorRe = regexp.MustCompile(`(?i),|\band\b`)

// parseHead reads the ids out of a declaration's head. It is all or nothing:
// an element it cannot read fails the whole head, so a task whose
// prerequisites are only half understood is reported rather than gated on
// half a list.
func (m *markdownBoldField) parseHead(head string) ([]ref, bool) {
	head = strings.TrimSpace(head)
	switch {
	case head == "":
		return nil, false
	case strings.EqualFold(head, nothingWord):
		return nil, true
	}

	var refs []ref
	for _, raw := range separatorRe.Split(head, -1) {
		elem := strings.TrimSpace(raw)
		if elem == "" {
			// A separator left dangling by the rationale cut: `S16, which ...`.
			continue
		}
		if elem == everyTask {
			refs = append(refs, ref{all: true, rel: ReleaseDone})
			continue
		}
		fields := strings.Fields(strings.Trim(elem, "`"))
		rel := ReleaseDone
		if n := len(fields); n > 1 && strings.EqualFold(fields[n-1], mergedWord) {
			rel, fields = ReleaseMerged, fields[:n-1]
		}
		switch {
		case len(fields) == 1 && m.idExact.MatchString(fields[0]):
			refs = append(refs, ref{from: fields[0], rel: rel})
		case len(fields) == 3 && strings.EqualFold(fields[1], rangeWord) &&
			m.idExact.MatchString(fields[0]) && m.idExact.MatchString(fields[2]):
			refs = append(refs, ref{from: fields[0], to: fields[2], rel: rel})
		default:
			return nil, false
		}
	}
	if len(refs) == 0 {
		return nil, false
	}
	return refs, true
}

// expandRange expands `BC-3 to BC-7` over the ids that exist, rather than
// over the integers: the numbering has gaps, and a split task adds a lettered
// id -- BC-28a -- that an arithmetic expansion would miss.
func expandRange(from, to string, defs map[string]Def) (ids []string, ok bool) {
	lo, loNum, loSuffix, loOK := splitID(from)
	hi, hiNum, hiSuffix, hiOK := splitID(to)
	// A range over a lettered id asks a different question -- which letters,
	// in what order -- and the measured lines never ask it.
	if !loOK || !hiOK || lo != hi || loSuffix != "" || hiSuffix != "" || loNum > hiNum {
		return nil, false
	}
	for id := range defs {
		prefix, num, _, split := splitID(id)
		if split && prefix == lo && num >= loNum && num <= hiNum {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, true
}

// splitID cuts an id into its prefix, its number and its letter suffix, so
// that two ids can be told to belong to one numbering. `BC-28d` is `BC-`, 28
// and `d`.
func splitID(id string) (prefix string, num int, suffix string, ok bool) {
	end := len(id)
	for end > 0 && isLetter(id[end-1]) {
		end--
	}
	start := end
	for start > 0 && isDigit(id[start-1]) {
		start--
	}
	if start == end {
		return "", 0, "", false
	}
	num, err := strconv.Atoi(id[start:end])
	if err != nil {
		return "", 0, "", false
	}
	return id[:start], num, id[end:], true
}

// fenceMarker returns the delimiter opening or closing a fenced code block,
// or the empty string for an ordinary line.
func fenceMarker(line string) string {
	if m := fenceRe.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return ""
}

func isLetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

func isDigit(b byte) bool { return b >= '0' && b <= '9' }
