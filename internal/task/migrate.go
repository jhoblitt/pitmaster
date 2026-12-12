package task

// The migration, which runs once, before any of the rest of this package has
// anything to read.
//
// Everything else here fails loudly. This file writes events that cannot be
// deleted, about history nobody can reconstruct, so its rule is narrower than
// the rest of the package's: it records only what its inputs vouch for, says
// in each record what vouches for it, and states the remainder as a list a
// human reads once.
//
// Three mechanisms earlier drafts invented are deliberately absent, each
// having been a way of carrying ignorance forward rather than resolving it: an
// adjudication event for the closes no ledger corroborates, a STANDING finding
// for the tasks no record names, and a refusal to run while a dependency line
// does not parse. Measured against the first consumer, carrying it forward
// cost a first morning with about 345 standing findings and 61 of 85 open
// tasks blocked behind prerequisites nothing vouched for, which is how a tool
// is bypassed in its first week. There is no Adjudicate verb either: an
// ungated command that marks a task done was the cheapest dishonest path in
// the design, and the design deleted it.
//
// What is left is three answers to the same question. SeedDefs says what
// exists. Backfill says what finished, and on whose word. Unrecorded says what
// nothing says anything about -- once, to the reviewer the migration is run in
// front of, rather than every morning for ever.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// FindingUnrecorded reports a task the hand records say nothing whatever
// about: not finished, not under way, which a hand-kept file writes as no line
// for the task at all. Measured at the design's writing, 79 of the first
// consumer's 264 ids -- tasks nobody had started.
//
// It is the migration's kind, and nothing that runs more than once produces
// it. That is the whole of the difference from the "unrecorded" kind the
// design deleted: that one was reconciliation's, so the same 79 ids were
// reported every day as if that were news, and a report whose standing
// findings are mostly last month's is a report nobody reads. The ids
// themselves are worth stating exactly once, which is what Unrecorded is for.
const FindingUnrecorded FindingKind = "unrecorded"

// MigrationActor is the actor of every event the migration writes.
//
// It is a constant rather than a parameter because nobody made these
// judgments. A ClosedAtAdoption event records that a task was finished before
// the log existed; naming a person as its actor would attribute every one of
// those closes to somebody who decided none of them, which is the laundering
// the design deleted Adjudicate to prevent. Actor is provenance and not
// identity (event.go), and the honest provenance here is the migration.
const MigrationActor = "pitmaster-migrate"

// markdownExt is the extension of a file the migration reads, both for plans
// and for ledgers.
const markdownExt = ".md"

// seedGrammar is the dialect, and the two spellings, the migration reads a
// plan directory with.
//
// It is fixed here rather than taken from a Config because the migration runs
// before the repository it is migrating has committed a config -- seeding is
// how that repository gets one -- and LoadConfig refuses a ref that holds none
// (config.go, ErrNoConfig).
//
// The id pattern is the one docs/config.md documents, widened by a single
// alternative: a suffix that is a word rather than digits. The first consumer
// uses it exactly once, for T-gate, and measured over its plan files the
// widened alternative matches that one heading and no other. The widening is
// here and not left to a later count because an id the pattern cannot spell is
// a heading the dialect reads as prose and never seeds -- the one way a
// definition is lost in silence (markdown.go, Read).
var seedGrammar = GrammarConfig{
	Name:  GrammarMarkdownBoldField,
	Field: "Depends on:",
	ID:    `[A-Za-z]+(?:-?[0-9]+[a-z]?|-[a-z]+)`,
}

// SeedDefs reads a plan directory, at a ref, into one definition per heading.
//
// planDir is a path from the repository root, and the files are read out of
// ref's tree through git, as LoadConfig and LoadDefs read theirs (gitread.go,
// and the design's "Definitions are read at a pinned ref, never from the
// working tree"). An earlier draft read the working tree, on the argument that
// nothing the seed returns is a judgment. Measured against the first consumer
// on 2026-12-11, a clone 209 commits behind origin/main seeded 194 definitions
// where the ref held 264: 70 tasks lost, with no error and nothing to say so.
// What is seeded is what every later verb reads definitions for, so the two
// have to be read from the same tree or the migration registers a board the
// rest of the tool does not have.
//
// The definitions carry their parsed blockers and NO criteria, and that is
// what keeps the migration from making anything startable: a definition with
// no criteria refines to Draft whatever its blockers say, and both gates
// refuse it (graph.go, Refine; gate.go, RefusalCriteria). Writing the criteria
// here was available and is refused -- they are written and reviewed in their
// own pull request, where somebody reads what finishing each task is going to
// mean.
//
// An id some heading already seeded is left alone and reported. The first
// definition in the first file, in the directory's sorted order, is the one
// returned, so a second heading claiming an id can neither overwrite it nor
// make the seed depend on the order a listing happened to come back in.
//
// The findings are a worklist, not errors, and a caller hands them to
// BuildGraph exactly as it hands over LoadDefs' (def.go, FindingKind): a
// flagged or unparsed declaration yields no blockers at all, and the graph
// must hold such a task rather than report it startable.
//
// What it does not read is the repository's config, which is why it takes a
// directory rather than that config's plan globs: the migration is how a
// repository gets its first log, and LoadConfig refuses a ref holding no
// config at all (config.go, ErrNoConfig). The dialect is seedGrammar's for the
// same reason.
func SeedDefs(repo, ref, planDir string) ([]Def, []Finding, error) {
	g, err := NewGrammar(seedGrammar)
	if err != nil {
		return nil, nil, err
	}
	dir := path.Clean(filepath.ToSlash(planDir))
	if path.IsAbs(dir) {
		return nil, nil, fmt.Errorf("the plan directory %s is absolute, and it is read out of %s as a path from the repository root", planDir, ref)
	}
	// The pathspec narrows the listing, and "." is not one git reads against
	// the repository root: the whole tree is the listing for it.
	var pathspecs []string
	if dir != "." {
		pathspecs = append(pathspecs, dir)
	}
	paths, err := treePaths(repo, ref, pathspecs...)
	if err != nil {
		return nil, nil, fmt.Errorf("listing the plan directory %s at %s: %w", dir, ref, err)
	}
	slices.Sort(paths)

	var plans []string
	for _, p := range paths {
		// Plans only, and only the directory named: a plan directory's
		// subdirectories hold research notes and drafts, whose headings are
		// written in the same shape and are not definitions of anything. The
		// listing is recursive, so the directory test is what excludes them.
		if path.Dir(p) == dir && strings.EqualFold(path.Ext(p), markdownExt) {
			plans = append(plans, p)
		}
	}
	if len(plans) == 0 {
		// Named rather than left to the refusal below, which would read as a
		// directory of plans that declares nothing: the likely cause is a
		// plan directory that is not in ref's tree under that path at all.
		return nil, nil, fmt.Errorf("the plan directory %s holds no %s file at %s", dir, markdownExt, ref)
	}

	var findings []Finding
	var declared []Declared
	for _, p := range plans {
		// catBlob, not readBlob: the path came out of the listing above, so
		// its existence does not need another git process to confirm.
		data, readErr := catBlob(repo, ref, p)
		if readErr != nil {
			return nil, nil, fmt.Errorf("reading the plan file %s at %s: %w", p, ref, readErr)
		}
		decs, found := g.Read(Source{Path: p, Data: data})
		declared = append(declared, decs...)
		findings = append(findings, found...)
	}

	defs := make(map[string]Def, len(declared))
	seededAt := make(map[string]string, len(declared))
	kept := make([]Declared, 0, len(declared))
	for i := range declared {
		id := declared[i].Def.ID
		loc := at(declared[i].Path, declared[i].HeadingLine)
		if first, seeded := seededAt[id]; seeded {
			findings = append(findings, Finding{
				Kind: FindingDuplicate,
				Task: id,
				Loc:  loc,
				Msg:  "this id already has a definition, the one at " + first + ", which is left as it stands",
			})
			continue
		}
		defs[id], seededAt[id] = declared[i].Def, loc
		kept = append(kept, declared[i])
	}
	if len(defs) == 0 {
		// A seed that found nothing would report nothing wrong, and that
		// reads as success -- the failure config.go refuses for the same
		// reason. The likely cause is a directory that is not the plans'.
		return nil, nil, fmt.Errorf("%s at %s holds no definition, so there is nothing to seed", dir, ref)
	}

	// Blockers come last, as in loadDefs: a range expands over the ids that
	// exist and an unknown prerequisite is named as one, and neither question
	// can be answered until every definition is in the map.
	for i := range kept {
		id := kept[i].Def.ID
		blockers, found := g.Blockers(kept[i], defs)
		findings = append(findings, found...)
		def := defs[id]
		def.Blockers = blockers
		defs[id] = def
	}

	seeded := make([]Def, 0, len(defs))
	for _, id := range slices.Sorted(maps.Keys(defs)) {
		seeded = append(seeded, defs[id])
	}
	return seeded, findings, nil
}

// readFile reads one of the two records the migration was pointed at: the
// hand-kept file and a ledger. Neither is in the tracked repository's tree --
// they are the records that came before it -- so these two are read from the
// filesystem where everything else, the plans included, is read from a ref
// (gitread.go). Every path is one the caller named, and no untrusted input
// reaches one.
//
//nolint:gosec // the paths are the caller's own, as the paragraph above says.
func readFile(p string) ([]byte, error) { return os.ReadFile(p) }

// handState is what one line of a hand-kept file says about a task. The
// vocabulary is the file's own: done means merged, busy means dispatched, in
// review or open as a pull request, and no line at all means waiting.
type handState string

const (
	handDone handState = "done"
	handBusy handState = "busy"
)

// handRecord is the line that counts for one task, and where to read it.
type handRecord struct {
	state handState
	loc   string
}

// commentMark opens a comment in a hand-kept file, anywhere on a line. See
// parseHand for why a record may carry one and what the record is then.
const commentMark = "#"

// Backfill reads the hand records and the ledgers into the closes the log
// adopts.
//
// It writes one ClosedAtAdoption event for EVERY task the hand file marks
// done, corroborated or not, and reports none of them. Closing the
// corroborated ones and leaving the rest in some other state is what the
// design measured and rejected: it made the bar read 57 of 264, listed 31
// finished tasks as startable, and blocked 61 of 85 open tasks behind
// prerequisites nothing vouched for. What differs between a corroborated close
// and an uncorroborated one is the event's own Reason, which names the ledger
// line where there is one and says there is none where there is not. So each
// record states its own basis, and the count in the hand file is never
// evidence for any particular task.
//
// It reports no finding at all. History is a count on the bar -- the closes
// fold to done and the bar counts them -- and not a defect to be reported
// every morning; and a record it cannot read is a refusal to run rather than
// a finding, for the reason parseHand states.
//
// The events carry no evidence and no definition hash. ClosedAtAdoption means
// work finished before the log existed, and evidence is what a close against
// criteria records (status.go, UnwitnessedClose); attaching a ledger line as a
// Result would dress a record of a merge up as a checked obligation. A hash
// would pin a definition these records were never made against.
//
// Three kinds it deliberately does not write. No Shipped: Sync is the only
// writer of that kind, and the history it cannot derive is the committed
// task-to-pull-request table (ParseShipmentTable). No Registered: a
// ClosedAtAdoption event folds a task the log never registered straight to
// done (fold.go). And no Adoption: the log's first event pins the commit after
// which a merged pull request is expected to name a task (event.go, Adoption),
// and neither a hand file nor a ledger names a commit, so the command that
// runs the migration appends it from the boundary it is given.
//
// The events are in their task ids' order, so that two runs over one hand file
// produce one log and a dry run can be diffed against what was appended. The
// locations in a Reason are the paths as given: a caller passing an absolute
// path writes an absolute path into a log that is published, so the command
// names the records as the repository names them.
func Backfill(hand, ledgerDir string) ([]Event, error) {
	records, err := parseHand(hand)
	if err != nil {
		return nil, err
	}
	merges, err := scanLedgers(ledgerDir)
	if err != nil {
		return nil, err
	}

	events := make([]Event, 0, len(records))
	for _, id := range slices.Sorted(maps.Keys(records)) {
		// A busy task gets no event. It is work in flight, and the log records
		// a claim when somebody makes one; a claim invented here would name
		// an actor who never claimed it.
		if records[id].state != handDone {
			continue
		}
		events = append(events, Event{
			Task:   id,
			Kind:   ClosedAtAdoption,
			Actor:  MigrationActor,
			Reason: adoptionReason(records[id].loc, merges[id]),
		})
	}
	return events, nil
}

// adoptionReason states what vouches for one adoption close, which is the
// whole of what distinguishes a corroborated close from an uncorroborated one
// in this design. Both are written; only one of them can name a second record.
func adoptionReason(handLoc, mergeLoc string) string {
	if mergeLoc == "" {
		return fmt.Sprintf("finished before the log existed: %s marks it done, and no ledger line records a merged pull request for it", handLoc)
	}
	return fmt.Sprintf("finished before the log existed: %s marks it done, and %s records the merged pull request", handLoc, mergeLoc)
}

// Unrecorded lists every seeded task the hand record says nothing whatever
// about.
//
// It takes the definitions and the hand file together because neither alone
// can say it: the definitions are the whole of what exists, the hand file is
// the whole of what anybody wrote down, and the tasks with no record are the
// difference. Backfill cannot report them, having never seen a definition, and
// SeedDefs cannot, having never seen a record.
//
// A finding here is the migration's "and this is what is left", which is the
// honest half of a migration that claims only what it can defend. It names no
// defect: a task nobody has started is the ordinary state of a plan, and
// FindingUnrecorded says why it is stated once rather than daily.
func Unrecorded(defs []Def, hand string) ([]Finding, error) {
	records, err := parseHand(hand)
	if err != nil {
		return nil, err
	}
	var findings []Finding
	for _, def := range defs {
		if _, recorded := records[def.ID]; recorded {
			continue
		}
		findings = append(findings, Finding{
			Kind: FindingUnrecorded,
			Task: def.ID,
			Loc:  hand,
			Msg:  "no line of the hand record names this task, so nothing says whether anybody has started it",
		})
	}
	return findings, nil
}

// parseHand reads a hand-kept file into the line that counts for each task.
//
// The format is the file's own: a record is a task id and a state, the LAST
// record for a task is the one that counts, because the file is appended to as
// work moves and a task reads busy and then done further down, and a comment
// mark opens a comment that runs to the end of the line.
//
// Every defect is an error, naming the file and the line, and no line is
// skipped. That is ParseShipmentTable's rule and it is here for
// ParseShipmentTable's reason: a record here mints a ClosedAtAdoption event,
// which says merged work exists, in a log nobody can edit afterwards. Reading
// a line this file was never meant to hold is the one failure a reader of the
// log could not detect, and a run that could not read the records is a refusal
// rather than a count that happens to be low. The two defaults were measured
// against the first consumer on 2026-12-11: its 142-row file carries a
// trailing comment on every row, which the whole-line comment rule read as 142
// unreadable lines, and the run reported 0 closes and 0 errors -- a file 100%
// unreadable was indistinguishable from a file saying nothing had finished.
//
// A comment is accepted at the end of a record as well as on a line of its
// own, which is the same cut in both cases: the mark ends the record and the
// fields before it must be exactly an id and a state, so a trailing note makes
// nothing ambiguous and nothing is guessed at. It is accepted rather than
// refused because the first consumer's file writes the ledger line each close
// was read from after the mark, and the basis for a close beside the close is
// what adoptionReason exists to carry: a format that refused it would be a
// format that asked for the provenance to be deleted. Neither an id this
// grammar spells nor a state can contain the mark, so the cut cannot eat part
// of a record.
//
// A record whose id the grammar cannot spell is refused, and that check is the
// one thing standing between a typo and a permanent, undeletable close of a
// task nobody has. Measured on the first consumer, it is also the whole of the
// difference between the 180 records the file marks done and the 179 tasks this
// closes: the odd one is `V12b-p`, which no plan heading declares and which
// this grammar does not spell.
func parseHand(handFile string) (map[string]handRecord, error) {
	exact, _, err := idPattern(seedGrammar.ID)
	if err != nil {
		return nil, err
	}
	data, err := readFile(handFile)
	if err != nil {
		return nil, fmt.Errorf("reading the hand records: %w", err)
	}

	records := make(map[string]handRecord)
	for n, line := range strings.Split(string(data), "\n") {
		record, _, _ := strings.Cut(line, commentMark)
		fields := strings.Fields(record)
		if len(fields) == 0 {
			continue
		}
		loc := at(handFile, n+1)
		if len(fields) != 2 {
			return nil, fmt.Errorf("the hand record at %s reads %q, and a record is a task id and one of %s or %s",
				loc, strings.TrimSpace(record), handDone, handBusy)
		}
		id, state := fields[0], handState(strings.ToLower(fields[1]))
		if !exact.MatchString(id) {
			return nil, fmt.Errorf("the hand record at %s names %q, which is not an id this grammar spells, so the task it means cannot be closed",
				loc, id)
		}
		if state != handDone && state != handBusy {
			return nil, fmt.Errorf("the hand record at %s states %q, which is neither %s nor %s, so what it says about the task is unknown",
				loc, fields[1], handDone, handBusy)
		}
		records[id] = handRecord{state: state, loc: loc}
	}
	return records, nil
}

// ledgerSubjectRe matches a ledger line whose SUBJECT is a task. The ledgers
// are Markdown lists, and a line about a task opens with its id, optionally
// behind the word Task and optionally followed by a parenthesised note, which
// is how they label the parts a task shipped in.
var ledgerSubjectRe = regexp.MustCompile(`^\s*[-*+]\s+(?:[Tt]ask\s+)?(` + seedGrammar.ID + `)\b(?:\s*\([^)]*\))?\s*:?`)

// mergeAssertionRe matches a claim that the work merged as a numbered pull
// request. The number is required, because it is the thing a reviewer can
// open; a bare "merged" is also how the ledgers describe a trial merge.
var mergeAssertionRe = regexp.MustCompile(`(?i)\bmerged\b\s*(?:in|at|as|via)?\s*#\d+`)

// clauseMarks open an aside, and so end the clause before them.
const clauseMarks = "(;"

// scanLedgers reads every ledger under dir into the first line that
// corroborates each task's merge.
//
// A corroborating line is one whose subject is the task and whose subject's
// own clause says that the work merged as a numbered pull request. The rule is
// deliberately tight, and every step of the tightening is measured against the
// first consumer's 180 hand-done tasks:
//
//   - any line mentioning the id, beside the word merged and a number: 179
//     corroborated, which is a rule that corroborates everything;
//   - the id as the line's SUBJECT, assertion anywhere on the line: 61;
//   - the assertion in the subject's OWN clause: 59, against the design's 57
//     measured two days earlier.
//
// What each step excludes is a line that says something else. The loose rule
// reads `- S2: override_check PASS (merged tree 0052b8c onto 386cd7f); draft
// PR #330 opened` as a merge, where it records a trial merge of a draft; the
// clause rule stops `- Task BC-19: dispatched (BC-18 merged in #403)` from
// corroborating BC-19 with BC-18's merge.
//
// Corroboration gates no event -- every hand-done task is closed either way,
// and only the Reason differs -- so a loose rule buys nothing and costs an
// overstatement, of what vouches for a close, in a record that is published
// and cannot be edited. Under-claiming costs a weaker sentence in one Reason.
//
// The walk is recursive and reads every Markdown file, the ledgers of the
// first consumer sitting one per unit directory. That is the tight rule paying
// for itself: over the whole 3,250-file tree the same rule corroborates 60
// rather than 59. Which line is named, where several corroborate, is the
// walk's order, so two runs write one Reason.
func scanLedgers(dir string) (map[string]string, error) {
	merges := make(map[string]string)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.EqualFold(filepath.Ext(d.Name()), markdownExt) {
			return nil
		}
		data, err := readFile(p)
		if err != nil {
			return err
		}
		for n, line := range strings.Split(string(data), "\n") {
			// Indexes, not the substrings: the id is one submatch and the
			// subject's clause starts where the whole match ends.
			// Four indexes: the whole match, then the id's group.
			m := ledgerSubjectRe.FindStringSubmatchIndex(line)
			if len(m) < 4 || !mergeAssertionRe.MatchString(subjectClause(line[m[1]:])) {
				continue
			}
			if id := line[m[2]:m[3]]; merges[id] == "" {
				merges[id] = at(p, n+1)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading the ledgers: %w", err)
	}
	return merges, nil
}

// subjectClause is the part of a ledger line that is about its subject: what
// follows the subject up to the first mark that opens an aside. A ledger
// line's asides name other tasks, and reading one as the subject's own is how
// `- Task BC-19: dispatched (BC-18 merged in #403)` would corroborate BC-19.
func subjectClause(rest string) string {
	if i := strings.IndexAny(rest, clauseMarks); i >= 0 {
		return rest[:i]
	}
	return rest
}

// ShipmentRow is one row of the migration's task-to-pull-request table: the
// whole of the history Sync cannot derive for itself, because no pull-request
// body in the first consumer's repository has ever carried a trailer and the
// reconciliation would otherwise recover none of the 18 tasks that merged
// before the tool existed.
//
// Every field is required, and the commit and the branch are why. A row
// asserting only that a task shipped in a pull request is unreviewable -- the
// reviewer has nothing of their own to check it against -- and a wrong row
// cannot be undone in an append-only log. With the merge commit and the branch
// on the row, git answers for it without anybody's word.
//
// The table is reviewed and committed before the tool runs. That is the whole
// of the migration's debt, paid once, in the one place where being wrong is
// still cheap.
type ShipmentRow struct {
	Task string `yaml:"task"`

	// PR is the pull request as owner/repo#number, never a bare number: the
	// first consumer's work lands in three repositories and bare numbers
	// collide across all three.
	PR string `yaml:"pr"`

	// Commit is the pull request's merge commit, in full. An abbreviated id is
	// ambiguous, and the full one is what git prints and what GitHub's API
	// returns, so requiring it costs the author nothing.
	Commit string `yaml:"merge_commit"`

	// Branch is the branch the work was on, which is the second thing a
	// reviewer can check without taking the row's word for anything.
	Branch string `yaml:"branch"`
}

// prRe matches a pull request named as owner/repo#number.
var prRe = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*#[0-9]+\z`)

// commitRe matches a full object name.
var commitRe = regexp.MustCompile(`\A[0-9a-f]{40}\z`)

// ParseShipmentTable reads the migration's task-to-pull-request table.
//
// Every defect in it is an error, and no row is skipped with a finding. That
// is the opposite of how this package reads a repository's plans, and the
// difference is what the rows do: a plan line that will not parse holds a
// task, while a row here mints a record that merged work exists, in a log
// nobody can edit afterwards. The table is small, hand-written and reviewed,
// so a row that does not say what it has to say is a refusal to run rather
// than a line in a report.
//
// An unknown key is refused for the reason config.go refuses one: a misspelled
// `merge_commit` would otherwise leave the field empty, and a row with no
// merge commit is the unreviewable row this shape exists to forbid.
func ParseShipmentTable(data []byte) ([]ShipmentRow, error) {
	exact, _, err := idPattern(seedGrammar.ID)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var rows []ShipmentRow
	// A document holding nothing but comments decodes as the end of the
	// input, and it is a table with no row rather than a parse failure: the
	// refusal below is the one that says what is wrong with it.
	if err := dec.Decode(&rows); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parsing the shipment table: %w", err)
	}
	if len(rows) == 0 {
		// A repository with nothing to recover has no table. An empty one
		// reads as a migration that recovered everything it meant to.
		return nil, errors.New("the shipment table holds no row, so there is no history for it to recover")
	}

	seen := make(map[ShipmentRow]int, len(rows))
	for i, row := range rows {
		// The row number is 1-based, because it is read out of a file a human
		// is about to open.
		num := i + 1
		switch {
		case !exact.MatchString(row.Task):
			return nil, fmt.Errorf("row %d names the task %q, which is not an id this grammar spells", num, row.Task)
		case !prRe.MatchString(row.PR):
			return nil, fmt.Errorf("row %d names the pull request %q, and a row names one as owner/repo#number, since bare numbers collide across the repositories the work lands in", num, row.PR)
		case !commitRe.MatchString(row.Commit):
			return nil, fmt.Errorf("row %d names the merge commit %q, and a row carries the full object name, which is what makes it checkable", num, row.Commit)
		case strings.TrimSpace(row.Branch) == "" || len(strings.Fields(row.Branch)) != 1:
			return nil, fmt.Errorf("row %d names the branch %q, and a row carries the one branch the work was on", num, row.Branch)
		}
		// A task ships in as many pull requests as it takes, so two rows for
		// one task are ordinary. Two identical rows are a copy somebody
		// forgot to edit, and would record one merge twice.
		if first, repeated := seen[row]; repeated {
			return nil, fmt.Errorf("row %d repeats row %d exactly", num, first)
		}
		seen[row] = num
	}
	return rows, nil
}
