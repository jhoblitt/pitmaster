package task

// The reviewed records: the truths about merged work that nothing can derive
// and a person has to assert, in a file a reviewer checks before it is
// committed.
//
// There is one today, the migration's task-to-pull-request table, which says
// which task a pull request shipped where no body ever carried a trailer
// (migrate.go, ParseShipmentTable). It exists because the derivable route is
// shut off deliberately: Sync refuses to attribute a pull request whose body
// was edited after its merge, a trailer read later being evidence only of what
// a body claims now (reconcile.go, unedited). So a trailer added to a merged
// body today is ignored, correctly, and what is left is a channel a reviewer
// can check.
//
// The rule every such record reads by is stated once here. Every defect in a
// row is an error, and no row is skipped with a finding: a row mints, or
// retires, a record about merged work, which is the opposite of how this
// package reads a repository's plans, where a line that will not parse still
// holds a task. The file is small, hand-written and reviewed, so a row that
// does not say what it has to say is a refusal to run rather than a line in a
// report.

import (
	"bytes"
	"errors"
	"io"

	"go.yaml.in/yaml/v3"
)

// decodeDocs reads EVERY document of a reviewed table into one slice of rows.
//
// The loop is the whole of it. yaml's decoder yields ONE document per Decode,
// so a single call reads the rows before the first `---` and drops everything
// after it with no error at all. Measured on a four-row table split in two:
// two rows read, exit 0, nothing said -- in the function whose doc promises
// that no row is skipped. A promise a decoder quietly breaks is worse than no
// promise, so the two are made to agree here, in the one place every reviewed
// table reads through.
//
// Looping rather than refusing a second document, because `---` is valid YAML
// that says exactly what it looks like: a reviewer who read four rows and a
// tool that read four rows then agree. Refusing would make the tool disagree
// with the reviewer about what a correct file says, and a record assembled by
// concatenating two reviewed blocks is an ordinary way to keep one.
//
// strict is KnownFields, and every typed read passes it: a misspelled key
// would otherwise leave its field empty, and a row with an empty required
// field is the unreviewable row these shapes exist to forbid (config.go,
// LoadConfig).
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
