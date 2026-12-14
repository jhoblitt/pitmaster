package cli

import (
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// newMigrateCmd runs the migration, once.
func newMigrateCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "seed the log from the records that came before it, once",
		Long: `migrate writes the log's first events from the records kept by hand.

It runs once, in front of a reviewer, and --dry-run is how it is read before
it is run: the log is append-only, so a wrong event here cannot be withdrawn.

--plans is a path from the repository root and is read at --ref, as every
other definition read is: a seed from the working tree registers a board the
other verbs do not have, and a checkout 209 commits behind seeded 194 of 264.

The hand records and the ledgers are read from the filesystem, being the
records that came before the repository's log. Every line of the hand records
is read or the run is refused, naming the file and the line: a line nobody
could read would otherwise cost a close that cannot be withdrawn. A record is
<id> done or <id> busy, a # opens a comment that runs to the end of its line,
and a task with no line at all is waiting.

Four kinds of event, in this order:

  adoption            the boundary before which the work was tracked by
                      hand. It is the log's FIRST event, and that is the whole
                      of what it means: nothing demands a trailer of a pull
                      request, so nothing dates a demand. What it bounds is
                      the window the forge is read in -- a body from before it
                      cannot name a task the board holds, because the board's
                      ids did not exist yet.
  registered          one per seeded task that the hand records do not close.
                      A task with no event has no status at all, so without
                      these the board would show the open work as
                      unregistered and refuse every claim on it.
  closed_at_adoption  one per task the hand records mark done, corroborated
                      or not, each stating in its own reason what vouches for
                      it. Closing only the corroborated ones is what made the
                      bar read 57 of 264 and listed 31 finished tasks as
                      startable.
  shipped             one per row of the reviewed task-to-pull-request table,
                      written through sync, which is the only writer of that
                      kind. No pull request body of the first consumer has
                      ever carried a trailer, so a sync against the forge
                      would recover none of them.

The seeded definitions themselves are NOT written anywhere. They carry no
criteria by design -- a task with none is a draft both gates refuse -- and
what each task has to satisfy is written and reviewed in its own pull request.

It refuses a log that already holds events. A second run would append a second
adoption boundary and a second close for every finished task.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			m, err := migration(v)
			if err != nil {
				return err
			}
			return m.run(cmd.OutOrStdout(), v)
		},
	}
	flags := cmd.Flags()
	flags.String("plans", "", "the directory of plan files to seed definitions from, as a path from the repository root, read at --ref")
	flags.String("hand", "", "the hand-kept record of what is done and what is under way")
	flags.String("ledgers", "", "the directory of ledgers that corroborate a merge")
	flags.String("shipments", "", "the reviewed task-to-pull-request table, YAML; omit where there is no history to recover")
	flags.String("since", "", "the adoption boundary, RFC 3339: before it the work was tracked by hand")
	flags.Bool("dry-run", false, "print what would be written and write nothing")
	return cmd
}

// plan is what one migration would write and what it could not decide.
type plan struct {
	// since is the adoption boundary, as the Adoption event records it.
	since string

	// defs are the seeded definitions, which nothing writes: they are here
	// for the registrations and for the list of tasks nothing records.
	defs []task.Def

	// registered and closed are the events, in the order they are appended.
	registered []task.Event
	closed     []task.Event

	// shipments is the reviewed table, which reaches the log through sync, and
	// table is where it was read from: every shipment's reason names it.
	shipments []task.ShipmentRow
	table     string

	findings []task.Finding
}

// migration reads every input and decides what would be written, which is
// everything --dry-run prints and everything a run appends.
func migration(v *viper.Viper) (plan, error) {
	plans, err := required(v, "plans", "the migration seeds definitions from a directory of plan files")
	if err != nil {
		return plan{}, err
	}
	hand, err := required(v, "hand", "the migration reads what finished from the hand-kept record")
	if err != nil {
		return plan{}, err
	}
	ledgers, err := required(v, "ledgers", "the migration corroborates a close against the ledgers")
	if err != nil {
		return plan{}, err
	}
	since, err := required(v, "since",
		"the adoption boundary is the log's first event, and the window the forge is read in starts there")
	if err != nil {
		return plan{}, err
	}
	if _, parseErr := time.Parse(time.RFC3339, since); parseErr != nil {
		return plan{}, usagef("the adoption boundary %q is not an RFC 3339 time: %w", since, parseErr)
	}

	// The ref, never the working tree: what is seeded here is what every
	// later verb will read definitions for, and the two have to come out of
	// one tree (task.SeedDefs; session.go, defaultRef).
	defs, findings, err := task.SeedDefs(v.GetString("repo"), v.GetString("ref"), plans)
	if err != nil {
		return plan{}, err
	}
	// Every defect in the hand records is an error, for the reason every
	// defect in the shipment table is: both mint a record that work finished,
	// in a log nobody can edit afterwards (task.ParseShipmentTable).
	closed, err := task.Backfill(hand, ledgers)
	if err != nil {
		return plan{}, err
	}
	unrecorded, err := task.Unrecorded(defs, hand)
	if err != nil {
		return plan{}, err
	}

	p := plan{
		since:    since,
		defs:     defs,
		closed:   closed,
		findings: append(findings, unrecorded...),
	}
	if src := v.GetString("shipments"); src != "" {
		data, readErr := readSource(src, nil)
		if readErr != nil {
			return plan{}, readErr
		}
		rows, parseErr := task.ParseShipmentTable(data)
		if parseErr != nil {
			// Every defect in the table is a refusal to run: a row mints a
			// record that merged work exists, in a log nobody can edit
			// afterwards, so it is settled in review and not in a report.
			return plan{}, parseErr
		}
		p.shipments = rows
		p.table = src
	}
	p.registered = registrations(defs, closed)
	return p, nil
}

// registrations is one Registered event per seeded task that the hand records
// do not close.
//
// A task the records close needs none: a ClosedAtAdoption event folds a task
// the log never registered straight to done (fold.go), and the close is the
// honest record of how it entered the board. A task they do not close needs
// one, because a task with no event has no status -- a status the fold
// invented for it would be a registration this tool made up -- and the claim
// gate refuses an unregistered task by name.
//
// The title comes from the seeded definition, and the actor is the migration:
// nobody typed these, and naming a person would attribute every one of them
// to somebody who registered none.
func registrations(defs []task.Def, closed []task.Event) []task.Event {
	closes := make(map[string]struct{}, len(closed))
	for i := range closed {
		closes[closed[i].Task] = struct{}{}
	}
	events := make([]task.Event, 0, len(defs))
	for _, def := range defs {
		if _, finished := closes[def.ID]; finished {
			continue
		}
		events = append(events, task.Event{
			Task:   def.ID,
			Kind:   task.Registered,
			Actor:  task.MigrationActor,
			Reason: def.Title,
		})
	}
	return events
}

// run writes the migration, or prints it.
func (p plan) run(w io.Writer, v *viper.Viper) error {
	if v.GetBool("dry-run") {
		p.report(w, "would write")
		return nil
	}

	l, err := initLog(v)
	if err != nil {
		return err
	}
	held, err := l.Read()
	if err != nil {
		return err
	}
	if len(held) > 0 {
		at, pinned := adoptionBoundary(held)
		if !pinned {
			at = "no boundary"
		}
		return refusalf("this log already holds %d events, and the migration writes the first ones: its adoption boundary is %s. A second run would pin a second boundary and close every finished task again, and nothing in an append-only log can withdraw either",
			len(held), at)
	}

	// The boundary first, and it is the only event here whose position
	// matters: it is what later verbs read to know when a merged pull request
	// began to be expected to name a task.
	adoption := task.Event{Kind: task.Adoption, Actor: task.MigrationActor, Reason: p.since}
	if appendErr := l.AppendAt(l.Tip(), adoption); appendErr != nil {
		return fmt.Errorf("pinning the adoption boundary: %w", appendErr)
	}
	// The registrations before the closes, so that a task which is both
	// registered and closed reads in the order it happened, and before the
	// shipments, because sync looks up only the tasks the log already holds
	// events for.
	for _, batch := range [][]task.Event{p.registered, p.closed} {
		for i := range batch {
			if appendErr := l.AppendAt(l.Tip(), batch[i]); appendErr != nil {
				return fmt.Errorf("recording %s as %s: %w", batch[i].Task, batch[i].Kind, appendErr)
			}
		}
	}

	shipped, err := p.recover(l)
	p.report(w, "wrote")
	fmt.Fprintf(w, "  %4d shipped\n", len(shipped))
	return err
}

// recover records the reviewed table's shipments.
//
// It goes through task.Sync, which is the only writer of a shipment, against
// a lookup that answers from the table and never asks the forge. The boundary
// is deliberately empty here: every row of this table merged BEFORE adoption,
// which is the whole reason the table exists, and a sync inside the boundary
// would leave all of them out.
func (p plan) recover(l *task.Log) ([]task.Event, error) {
	if len(p.shipments) == 0 {
		return nil, nil
	}
	prs, err := tableLookup(p.table, p.shipments)
	if err != nil {
		return nil, err
	}
	return task.Sync(l, prs, "")
}

// table answers what merged from the migration's reviewed rows.
type table struct{ byTask map[string][]task.PR }

// tableLookup indexes the reviewed table by task.
//
// No merge time is carried, which is why the migration's sync runs with no
// boundary: every row of this table merged before adoption, and that is the
// whole reason the table exists.
//
// The body is the row, written as the trailer the row asserts. task.Sync tests
// a lookup's attribution against the body at merge where it carries one and
// against PR.Edited where it does not (reconcile.go, shippable), and this
// lookup can honestly answer neither question about the forge: the rows
// predate the trailer, so no body of these pull requests ever named a task,
// and nothing here has asked the forge anything. What it has instead is the
// one thing those two arms stand in for -- a statement that this pull request
// shipped this task which somebody checked -- reviewed and committed, with the
// merge commit and the branch on the row so the reviewer had something of
// their own to check it against. Writing it as the trailer is how that reaches
// the test that asks for it.
//
// The body itself is never stored, and the shipment does not pass as a
// trailer's: PR.Attribution names the table on every row, so the event's
// reason says where the attribution came from and a reader of the log can
// tell a row-sourced shipment from a body-sourced one (owner, 2026-12-11).
func tableLookup(src string, rows []task.ShipmentRow) (table, error) {
	byTask := make(map[string][]task.PR, len(rows))
	for _, row := range rows {
		pr, err := task.ParsePR(row.PR)
		if err != nil {
			return table{}, fmt.Errorf("the shipment table's row for %s: %w", row.Task, err)
		}
		pr.MergeCommit = row.Commit
		pr.Body = trailerFor(row.Task)
		pr.Attribution = "the migration's reviewed shipment table, " + src
		byTask[row.Task] = append(byTask[row.Task], pr)
	}
	return table{byTask: byTask}, nil
}

// trailerFor writes one reviewed row as the body it stands in for.
func trailerFor(id string) string {
	return fmt.Sprintf("Task: %s\n\nThis body is the migration's reviewed shipment table, not a body this pull request ever carried.\n", id)
}

func (t table) MergedFor(id string) ([]task.PR, error) { return t.byTask[id], nil }

// MergedNamingUnknown is empty, and that is "the table does not answer this"
// rather than "there are none" -- a difference this type cannot express,
// because task.PRLookup has one arm here and not two.
//
// So this lookup goes to task.Sync and must never go to task.Reconcile, which
// would read the silence as a window in which no body named an id the board
// cannot place and report nothing wrong. The forge lookup is what answers that
// question; recover is the only caller here, and it calls Sync.
func (t table) MergedNamingUnknown() ([]task.Misnamed, error) { return nil, nil }

// report prints the migration, in the tense the caller is in.
func (p plan) report(w io.Writer, tense string) {
	fmt.Fprintf(w, "the adoption boundary is %s\n", p.since)
	fmt.Fprintf(w, "%d definitions seeded; %s:\n", len(p.defs), tense)
	fmt.Fprintf(w, "  %4d registered\n", len(p.registered))
	fmt.Fprintf(w, "  %4d closed at adoption\n", len(p.closed))
	if tense == "would write" {
		fmt.Fprintf(w, "  %4d shipped, from the reviewed table\n", len(p.shipments))
	}
	if len(p.findings) == 0 {
		return
	}
	fmt.Fprintf(w, "\nand this is what is left:\n")
	for _, f := range p.findings {
		fmt.Fprintf(w, "%-5s %s\n", f.Level(), f)
	}
	fmt.Fprintf(w, "\n%s\n", countBySeverity(p.findings))
}
