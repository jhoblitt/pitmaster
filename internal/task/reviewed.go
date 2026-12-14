package task

// The reviewed records: the truths about merged work that nothing can derive
// and a person has to assert, in a file a reviewer checks before it is
// committed.
//
// There are two. The migration's task-to-pull-request table says which task a
// pull request shipped where no body ever carried a trailer (migrate.go,
// ParseShipmentTable). The non-task record below says that a pull request
// merged after the adoption boundary was not task work at all, where no body
// carried `Task: none` either.
//
// Both exist because the same control shuts the derivable route off: Sync
// refuses to attribute a pull request whose body was edited after its merge,
// because a trailer read later is evidence only of what a body claims now
// (reconcile.go, unedited). Adding the trailer to a merged body today would
// therefore be ignored, correctly, and that is deliberate. What is left is a
// channel a reviewer can check, which is what these files are.
//
// So both read the same way, and the rule is stated once here. Every defect in
// a row is an error, and no row is skipped with a finding: a row mints, or
// retires, a record about merged work, which is the opposite of how this
// package reads a repository's plans, where a line that will not parse still
// holds a task. The table is small, hand-written and reviewed, so a row that
// does not say what it has to say is a refusal to run rather than a line in a
// report.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// decodeDocs reads EVERY document of a reviewed table into one slice of rows.
//
// The loop is the whole of it. yaml's decoder yields ONE document per Decode,
// so a single call reads the rows before the first `---` and drops everything
// after it with no error at all. Measured on a four-row table split in two:
// two rows read, exit 0, nothing said -- in the function whose doc promises
// that no row is skipped. A promise a decoder quietly breaks is worse than no
// promise, so the two are made to agree here, in the one place both tables
// read through.
//
// Looping rather than refusing a second document, because `---` is valid YAML
// that says exactly what it looks like: a reviewer who read four rows and a
// tool that read four rows then agree. Refusing would make the tool disagree
// with the reviewer about what a correct file says, and a record assembled by
// concatenating two reviewed blocks is an ordinary way to keep one.
//
// strict is KnownFields, and every typed read passes it: a misspelled key
// would otherwise leave its field empty, and a row with an empty required
// field is the unreviewable row both shapes exist to forbid (config.go,
// LoadConfig). The node read below passes false, yaml.Node accepting anything
// by construction.
func decodeDocs[T any](data []byte, strict bool) ([]T, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(strict)
	var rows []T
	for {
		var batch []T
		err := dec.Decode(&batch)
		// A document holding nothing but comments decodes as the end of the
		// input, and a table with no row at all is not a parse failure: each
		// caller's own refusal is the one that can say what is wrong with it.
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, batch...)
	}
}

// rowLines is the line each row of a reviewed table begins on, counted in the
// file rather than in its document, so that a reader given one opens the file
// at that line whatever `---` is above it.
//
// It is a second pass over the same bytes because the two things a row needs
// cannot come from one: yaml.Node carries the line and ignores KnownFields,
// while the typed decode enforces KnownFields and carries no line. The two
// passes read the same document stream, so row i of one is row i of the other.
func rowLines(data []byte) ([]int, error) {
	nodes, err := decodeDocs[yaml.Node](data, false)
	if err != nil {
		return nil, err
	}
	lines := make([]int, len(nodes))
	for i := range nodes {
		lines[i] = nodes[i].Line
	}
	return lines, nil
}

// NonTaskRow is one row of the record of merges that were not task work: one
// pull request, merged after the adoption boundary, that a person has read and
// says shipped no task.
//
// It is what `Task: none (<category>)` would have said had anybody written it
// in the body, and it exists for the pull requests where nobody could: the
// first consumer merged twelve of them during the conversion itself, before
// the pull-request check existed, so none carries a trailer and none can be
// given one now (see this file's head).
//
// Every field is required, and each is a thing a reviewer checks rather than
// takes on trust. A row asserting only that a merge was not task work is
// unreviewable -- the reviewer has nothing of their own to read it against --
// and a row that silences a real omission is the one failure this record could
// introduce, since what it retires is the finding that fires on nothing being
// written (reconcile.go, FindingUnattributed).
type NonTaskRow struct {
	// PR is the pull request as owner/repo#number, never a bare number: the
	// first consumer's work lands in three repositories and bare numbers
	// collide across all three.
	//
	// It names exactly ONE pull request, and ParsePR's pattern is anchored, so
	// neither a range nor a glob can be written here at all. That is the rule
	// and not a side effect: a row covering a span of numbers would retire
	// every finding in it, including the ones nobody has read, which is the
	// wholesale silence this record must never become.
	PR string `yaml:"pr"`

	// Commit is the pull request's merge commit, in full, and it is what the
	// reviewer actually reads: `git show` it, and the diff either does task
	// work or it does not. An abbreviated id is ambiguous, and the full one is
	// what git prints and what the forge returns, so requiring it costs the
	// author nothing.
	//
	// It is also COMPARED, and not merely stated. A reconciliation excuses a
	// pull request on this row only where the forge says it merged as this
	// commit (reconcile.go, vouches): matching on the pull request's name alone
	// would make the one checkable part of a row decorative, so a row would
	// excuse whatever that number turned out to have merged -- a re-merge, or a
	// head nobody read -- while attesting to a merge somebody else reviewed.
	//
	// There is no branch field, which the shipment table does have. The
	// question there is which task shipped in a pull request, where the branch
	// is a second independent pointer at the same work; the question here is
	// whether a diff does task work, which only the diff settles. A branch is
	// deleted on merge and reused afterwards, so requiring one would add a
	// field the reviewer often cannot check and nothing to the check they can.
	Commit string `yaml:"merge_commit"`

	// Category is the kind of work it was instead, in the vocabulary
	// `Task: none` already uses -- plan, registry, process, dependency, or
	// another word with the reason below.
	//
	// It is required because a bare none is an ERROR in the live channel
	// (reconcile.go, ParseTrailer): as a single word none is the one-call fix
	// for any red check, so it carries a category a reconciliation can compare
	// with what the pull request touched. A retroactive channel that accepted
	// less than the live gate asks for would be the lax path to the same
	// answer, which is the one thing a second channel must not be.
	Category string `yaml:"category"`

	// Reason is the one-line statement of what the merge did instead, and it
	// is what the reviewer compares the diff against.
	//
	// The category alone would not be checkable. A `none` answer's category is
	// checked by a later reconciliation against the files the pull request
	// touched, and a lookup carries no file list (reconcile.go, PRLookup), so
	// for a row written months after the merge the reason is what stands in
	// for that check: it says which merge this is meant to be about, in words
	// the diff either bears out or does not.
	Reason string `yaml:"reason"`

	// Loc is the file and line the row was read from, which every refusal
	// about the row names. It is not a field of the file: the record says
	// nothing about where it lives, and a row claiming a line would be a row
	// asserting its own provenance.
	Loc string `yaml:"-"`
}

// ParseNonTaskTable reads the record of merges that were not task work.
//
// file is where the data came from, and it is a parameter because every
// refusal here names a row somebody is about to open and fix. Every defect is
// an error and no row is skipped, for the reason this file's head states.
func ParseNonTaskTable(file string, data []byte) ([]NonTaskRow, error) {
	rows, err := decodeDocs[NonTaskRow](data, true)
	if err != nil {
		return nil, fmt.Errorf("parsing the non-task record %s: %w", file, err)
	}
	lines, err := rowLines(data)
	if err != nil {
		return nil, fmt.Errorf("locating the rows of the non-task record %s: %w", file, err)
	}
	if len(lines) != len(rows) {
		// Two reads of one document stream, so this cannot differ -- which is
		// exactly where a decoder's next surprise lands (forge.go, editOf), and
		// the surprise here would be a row reported at another row's line.
		return nil, fmt.Errorf("the non-task record %s read as %d rows and %d locations, so no row can be named reliably", file, len(rows), len(lines))
	}
	if len(rows) == 0 {
		// A repository with nothing to record has no file, and its config names
		// none. An empty one reads as a record that accounts for everything.
		return nil, fmt.Errorf("the non-task record %s holds no row, so there is nothing for it to account for", file)
	}

	seen := make(map[string]string, len(rows))
	for i := range rows {
		rows[i].Loc = at(file, lines[i])
		row := &rows[i]
		pr, prErr := ParsePR(row.PR)
		switch {
		case prErr != nil:
			return nil, fmt.Errorf("the row at %s: %w", row.Loc, prErr)
		case !commitRe.MatchString(row.Commit):
			return nil, fmt.Errorf("the row at %s names the merge commit %q, and a row carries the full object name, which is what a reviewer reads the merge with", row.Loc, row.Commit)
		case strings.TrimSpace(row.Category) == "":
			return nil, fmt.Errorf("the row at %s carries no category, and a row says which kind of work %s did instead -- %s -- as a %s %s trailer would have", row.Loc, pr, trailerCategories, trailerLabel, noneWord)
		case strings.TrimSpace(row.Reason) == "":
			return nil, fmt.Errorf("the row at %s carries no reason, and a row states what %s did instead in words its merge commit bears out", row.Loc, pr)
		}
		// A pull request merges once, so two rows for one of them are not two
		// shipments of one task -- they are a copy somebody forgot to edit, or
		// two reasons for one merge, and a reader cannot be told which.
		if first, repeated := seen[pr.String()]; repeated {
			return nil, fmt.Errorf("the row at %s names %s, which the row at %s already accounts for", row.Loc, pr, first)
		}
		seen[pr.String()] = row.Loc
	}
	return rows, nil
}

// LoadNonTask reads a tracked repository's non-task record out of ref.
//
// It is read from the ref and never from the working tree, which is the whole
// of what makes it a reviewed channel rather than a flag. A row read from a
// desktop's working tree would retire an error for whoever ran the command and
// for nobody else, while the reconciliation on the default branch went on
// reporting it -- and a record that counts before anybody has reviewed it is
// the same failure Sync refuses a body edited after its merge for.
//
// A repository that records no such merge names no file, and gets no rows and
// no error: the field is optional exactly as CriteriaDir is (config.go). A
// repository that names one and does not hold it is a refusal, because the
// rows it would have held are the errors a reconciliation is about to report.
func LoadNonTask(repo, ref string, cfg Config) ([]NonTaskRow, error) {
	if cfg.NonTaskFile == "" {
		return nil, nil
	}
	data, err := readBlob(repo, ref, cfg.NonTaskFile)
	switch {
	case errors.Is(err, ErrNotInTree):
		return nil, fmt.Errorf("%s names %s as the non-task record and %s does not hold it: the merges it accounts for are the ones a reconciliation is about to report", ConfigFile, cfg.NonTaskFile, ref)
	case err != nil:
		return nil, fmt.Errorf("reading the non-task record %s at %s: %w", cfg.NonTaskFile, ref, err)
	}
	return ParseNonTaskTable(cfg.NonTaskFile, data)
}

// treePath refuses a config path that cannot be read out of a tree: the file
// is read with git plumbing, which answers for paths from the repository root
// and for nothing else (gitread.go).
func treePath(field, p string) error {
	clean := path.Clean(filepath.ToSlash(p))
	switch {
	case path.IsAbs(clean):
		return fmt.Errorf("%s names %s, and the file is read out of a ref as a path from the repository root", field, p)
	case clean == ".." || strings.HasPrefix(clean, "../"):
		return fmt.Errorf("%s names %s, which leaves the repository", field, p)
	}
	return nil
}
