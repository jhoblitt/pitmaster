package task

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Release is when a blocker's prerequisite counts as released.
type Release string

// The release conditions. A dependency that waits for acceptance and one
// that waits only for a merge are different edges, and conflating them blocks
// a task's own follow-ups behind its acceptance.
const (
	// ReleaseMerged opens once the prerequisite's work has merged, before
	// anyone has accepted it.
	ReleaseMerged Release = "merged"

	// ReleaseDone opens only once the prerequisite is accepted. It is the
	// default: a declaration that says nothing about release says done.
	ReleaseDone Release = "done"
)

// GateOp is the operation a blocker holds.
type GateOp string

// The gated operations. One blocker primitive expresses both, so "this must
// land before I start" and "someone must accept this before I finish" are the
// same kind of edge with a different operation.
const (
	// OpClaim refuses a start while the blocker is unresolved.
	OpClaim GateOp = "claim"

	// OpClose refuses an acceptance while the blocker is unresolved.
	OpClose GateOp = "close"
)

// Blocker is one edge: the task it waits on, the operation it holds, and when
// the prerequisite counts as released.
type Blocker struct {
	Task string
	On   GateOp
	Rel  Release
}

// Criterion is one acceptance obligation. Command is the check that settles
// it where a command can; a criterion with no command is settled by a stated
// attestation instead.
type Criterion struct {
	Text    string   `yaml:"text"`
	Command []string `yaml:"command"`
}

// Def is one task as the tracked repository defines it.
//
// Unit comes from the definition, never from the id's prefix: a repository is
// free to define a WP- task inside its T unit, and the first consumer does.
// Heading is where the definition was found, so a later reconciliation can
// report a definition claiming a heading that no longer exists.
type Def struct {
	ID       string
	Title    string
	Unit     string
	Heading  string
	Criteria []Criterion
	Blockers []Blocker
}

// FindingKind says what a Finding reports. Reporting is a later task's; this
// is the minimum a load needs to say what it could not decide.
type FindingKind string

// The kinds of finding a load produces.
//
// Flagged and Unparsed both mean the same thing to a gate: the definition's
// blocker list is INCOMPLETE, so the task must never read as startable. The
// load cannot record that on Def, whose shape is fixed, so a caller that
// derives startability reads these findings alongside the definitions.
const (
	// FindingFlagged reports a declaration that was read but not settled, so
	// its blockers were deliberately not taken. A rationale tail naming an id
	// the head does not is the measured case: 35 of the first consumer's 263
	// lines do it, and parsing the head alone would drop a real edge with
	// nothing left to reveal it.
	FindingFlagged FindingKind = "flagged"

	// FindingUnparsed reports a declaration, or a criteria file, that could
	// not be read at all.
	FindingUnparsed FindingKind = "unparsed"

	// FindingUnknown reports a reference to a task id no definition declares:
	// a prerequisite, a range endpoint, or a criteria file. It is an ERROR,
	// not a worklist entry -- a dependency must name a task that is defined,
	// and anything else is an error (owner, 2026-12-14) -- so a load that
	// produces one makes a reconciliation red and the gates refuse the task by
	// name (reconcile.go, severityOf; gate.go, RefusalUndeclared).
	//
	// The edge is kept and not dropped. A blocker whose task nothing declares
	// is unresolved, which holds the task; dropping it would release one whose
	// prerequisite nobody can find.
	FindingUnknown FindingKind = "unknown"

	// FindingDuplicate reports two definitions claiming one id. Without it the
	// later definition would overwrite the earlier in the map and neither
	// would say so.
	FindingDuplicate FindingKind = "duplicate"
)

// Finding is one thing a load could not decide for itself, or one thing a
// reconciliation found the records and the world disagreeing about.
type Finding struct {
	Kind FindingKind

	// Task is the definition the finding is about, where there is one.
	Task string

	// Loc is where to look: a path from the repository root, and a line
	// number where the finding has one. It is the pull request where the
	// finding is about one, and empty where the finding lies between records
	// rather than on any line (graph.go, cycleFinding).
	Loc string

	Msg string

	// Severity is how much the finding matters, where its producer said. The
	// zero value means it did not: read it through Level, which answers from
	// the kind, and see reconcile.go, Severity, for what the levels mean and
	// which of them makes a reconciliation exit non-zero.
	Severity Severity
}

// String renders a finding as one line, for a report and for the golden file.
func (f Finding) String() string {
	return fmt.Sprintf("%s %s %s: %s", f.Kind, f.Task, f.Loc, f.Msg)
}

// at renders a location for Finding.Loc.
func at(p string, line int) string {
	if line <= 0 {
		return p
	}
	return fmt.Sprintf("%s:%d", p, line)
}

// Source is one definition file, read from a ref.
type Source struct {
	// Path is the file's path from the repository root.
	Path string

	Data []byte
}

// Declared is one definition as a grammar read it, with its dependency
// declaration still as written.
type Declared struct {
	// Def is the definition. Its Blockers are empty: they come from Dep, and
	// only once every definition is known.
	Def Def

	// Dep is the dependency declaration as written, continuation lines
	// already joined.
	Dep string

	// HasDep is false when the definition carries no declaration at all,
	// which is not the same as a declaration naming nothing: one says the
	// prerequisites are none, the other that nobody wrote them down.
	HasDep bool

	// Path, DepLine and HeadingLine locate the definition, so a finding can
	// name the line somebody has to read.
	Path        string
	DepLine     int
	HeadingLine int
}

// Grammar reads one repository's dialect of task definitions.
//
// pitmaster knows no repository's conventions. Where definitions live and how
// a dependency declaration reads are the tracked repository's own answers,
// named in its config, and markdownBoldField is the first dialect rather than
// this tool's built-in behavior. LoadDefs names no dialect: a second one is
// a constructor registered in NewGrammar and a file beside markdown.go.
//
// Reading is two steps because a declaration cannot become blockers until
// every definition is known: a range expands over the ids that exist, and a
// prerequisite no definition declares is a finding rather than a blocker
// invented out of a typo.
type Grammar interface {
	// Read reads one source into the definitions it declares, each paired
	// with its dependency declaration. A heading the dialect does not
	// recognize as a definition is not a finding: plan files are full of
	// prose headings.
	Read(src Source) ([]Declared, []Finding)

	// Blockers reads one declaration against every definition the set holds.
	// It returns no blockers for a declaration it flags: a task whose
	// prerequisites are not understood must not read as startable.
	Blockers(dec Declared, defs map[string]Def) ([]Blocker, []Finding)
}

// LoadDefs reads every definition cfg names out of ref.
//
// The findings are the load's worklist, not errors: a prerequisite naming an
// unknown id, a declaration a human must settle, a criteria file that will
// not parse. Only a failure to read the tree at all is an error. A caller
// that reports status must read the findings too -- see FindingKind -- and
// one that checks for vacuity must compare the counts itself, since a tree
// holding no definitions is not this function's error to raise.
func LoadDefs(repo, ref string, cfg Config) (map[string]Def, []Finding, error) {
	g, err := NewGrammar(cfg.Grammar)
	if err != nil {
		return nil, nil, err
	}
	return loadDefs(repo, ref, cfg, g)
}

// loadDefs is LoadDefs against a grammar already built. Everything here is
// dialect-independent: finding the sources, ordering them, refusing a repeated
// id, attaching criteria. The dialect is reached only through the interface.
func loadDefs(repo, ref string, cfg Config, g Grammar) (map[string]Def, []Finding, error) {
	paths, err := treePaths(repo, ref)
	if err != nil {
		return nil, nil, fmt.Errorf("listing %s: %w", ref, err)
	}
	slices.Sort(paths)

	var findings []Finding
	declared := make([]Declared, 0, len(paths))
	for _, p := range paths {
		if !matchesAny(cfg.PlanGlobs, p) {
			continue
		}
		// catBlob, not readBlob: the path came out of the listing above, so
		// its existence does not need another git process to confirm.
		data, readErr := catBlob(repo, ref, p)
		if readErr != nil {
			return nil, nil, fmt.Errorf("reading definitions: %w", readErr)
		}
		decs, found := g.Read(Source{Path: p, Data: data})
		declared = append(declared, decs...)
		findings = append(findings, found...)
	}

	defs := make(map[string]Def, len(declared))
	where := make(map[string]string, len(declared))
	kept := make([]Declared, 0, len(declared))
	for i := range declared {
		id := declared[i].Def.ID
		loc := at(declared[i].Path, declared[i].HeadingLine)
		if first, dup := where[id]; dup {
			findings = append(findings, Finding{
				Kind: FindingDuplicate,
				Task: id,
				Loc:  loc,
				Msg:  "a second definition claims this id; the one at " + first + " is the one loaded",
			})
			continue
		}
		defs[id] = declared[i].Def
		where[id] = loc
		kept = append(kept, declared[i])
	}

	critFindings, err := loadCriteria(repo, ref, cfg, paths, defs)
	if err != nil {
		return nil, nil, err
	}
	findings = append(findings, critFindings...)

	// Blockers come last: every definition is in the map by now, which is what
	// a range expansion and an unknown-id check both read.
	for i := range kept {
		blockers, found := g.Blockers(kept[i], defs)
		findings = append(findings, found...)
		id := kept[i].Def.ID
		def := defs[id]
		def.Blockers = blockers
		defs[id] = def
	}
	return defs, findings, nil
}

// matchesAny reports whether p matches one of the globs. The patterns are
// path.Match's, so a `*` stops at a slash and there is no `**`: a config
// naming a directory of plans lists it, and a load that silently walked below
// it would parse files nobody meant it to.
func matchesAny(globs []string, p string) bool {
	for _, glob := range globs {
		if ok, err := path.Match(glob, p); err == nil && ok {
			return true
		}
	}
	return false
}

// criteriaExt is the extension of a criteria file, whose base name is the
// task's id.
const criteriaExt = ".yml"

// loadCriteria attaches each definition's criteria. A task with no criteria
// file loads fine and has none; a criteria file naming no definition is a
// finding, because criteria nothing reads are criteria a close will never
// check.
func loadCriteria(repo, ref string, cfg Config, paths []string, defs map[string]Def) ([]Finding, error) {
	if cfg.CriteriaDir == "" {
		return nil, nil
	}
	var findings []Finding
	for _, p := range paths {
		dir, file := path.Split(p)
		if strings.TrimSuffix(dir, "/") != strings.TrimSuffix(cfg.CriteriaDir, "/") {
			continue
		}
		id, ok := strings.CutSuffix(file, criteriaExt)
		if !ok {
			continue
		}
		def, defined := defs[id]
		if !defined {
			findings = append(findings, Finding{
				Kind: FindingUnknown,
				Task: id,
				Loc:  p,
				Msg:  "a criteria file names a task no definition declares",
			})
			continue
		}
		data, err := catBlob(repo, ref, p)
		if err != nil {
			return nil, fmt.Errorf("reading criteria: %w", err)
		}
		criteria, err := parseCriteria(data)
		if err != nil {
			findings = append(findings, Finding{
				Kind: FindingUnparsed,
				Task: id,
				Loc:  p,
				Msg:  fmt.Sprintf("the criteria file does not parse: %v", err),
			})
			continue
		}
		def.Criteria = criteria
		defs[id] = def
	}
	return findings, nil
}

// parseCriteria reads a criteria file: a YAML sequence of criteria, in the
// order a result's position refers to. An unknown key is refused rather than
// dropped, so a misspelled field cannot quietly become a criterion with no
// command.
func parseCriteria(data []byte) ([]Criterion, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var criteria []Criterion
	if err := dec.Decode(&criteria); err != nil {
		return nil, err
	}
	for i, c := range criteria {
		if strings.TrimSpace(c.Text) == "" {
			return nil, fmt.Errorf("criterion %d has no text", i)
		}
	}
	return criteria, nil
}

// defDomain separates this hash from the event id's: see Event.ID.
const defDomain = "pitmaster.def"

// Hash fingerprints the part of a definition a gate reads: the task's id, its
// acceptance criteria and its blockers.
//
// No event pins it. Both judgments -- the claim and the close -- pin the
// criteria alone, because a hash that moves when a dependency line is
// rewritten says nothing about what the task had to satisfy, and comparing the
// two judgments through this one would report a difference on every plan edit
// (owner, 2026-12-11; gate.go, CriteriaPin). What this hash answers is whether
// two readings of the tracked repository read the same definition.
//
// The title, the unit and the heading are deliberately out, so that rewrapping
// a plan paragraph is not a change to the definition a gate read. The id is
// in, so that two tasks with identical criteria and blockers cannot share a
// hash and let a mix-up between them pass unseen.
//
// Whitespace inside a criterion's text is normalized away for the same
// reason: reflowing a line is not a change to what the task must satisfy.
// A command's arguments are hashed exactly, since whitespace in an argument
// is part of the argument.
//
// Blockers are sorted first, so declaring the same prerequisites in another
// order is not a change either.
func (d Def) Hash() string {
	buf := make([]byte, 0, 256)
	buf = appendFramed(buf, defDomain)
	buf = appendFramed(buf, d.ID)

	buf = appendFramed(buf, strconv.Itoa(len(d.Criteria)))
	for _, c := range d.Criteria {
		buf = appendFramed(buf, strings.Join(strings.Fields(c.Text), " "))
		buf = appendFramed(buf, strconv.Itoa(len(c.Command)))
		for _, arg := range c.Command {
			buf = appendFramed(buf, arg)
		}
	}

	blockers := slices.Clone(d.Blockers)
	slices.SortFunc(blockers, func(a, b Blocker) int {
		return cmp.Or(
			cmp.Compare(a.Task, b.Task),
			cmp.Compare(a.On, b.On),
			cmp.Compare(a.Rel, b.Rel),
		)
	})
	buf = appendFramed(buf, strconv.Itoa(len(blockers)))
	for _, b := range blockers {
		buf = appendFramed(buf, b.Task)
		buf = appendFramed(buf, string(b.On))
		buf = appendFramed(buf, string(b.Rel))
	}

	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:])
}
