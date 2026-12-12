package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// newSyncCmd derives shipments from the forge.
func newSyncCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "record what has merged, which is the only way a task becomes shipped",
		Long: `sync asks the forge what merged and records it, and is the ONLY writer of shipped.

A shipment is derived and never asserted. "A draft was opened" released
dependents a median of 31 minutes and at worst 146 hours early in the records
this replaces, and had no reverse edge for a pull request closed unmerged.

It is idempotent against the log rather than against a high-water mark: the
pull requests a task's shipped events already name are the ones not recorded
again, so running it on a timer and again on a merge notification is safe.

Nothing un-ships. A shipment whose pull request was reverted stays, and the
revert's own pull request is the next event.

Only tasks the log already holds events for are looked up. A merged pull
request naming a task nobody registered is not a registration this verb may
invent; it is what reconcile reports as unattributed.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := load(v)
			if err != nil {
				return err
			}
			l, err := openLog(v)
			if err != nil {
				return err
			}
			events, err := l.Read()
			if err != nil {
				return err
			}
			since, err := boundary(v, events)
			if err != nil {
				return err
			}
			prs, err := lookup(cmd.Context(), v, s, since)
			if err != nil {
				return err
			}

			// The events are what was appended, which on a failure is what
			// was appended before it: there is no rollback, every one of them
			// is in the log, and a caller that printed nothing on an error
			// would hide the ones that landed.
			appended, syncErr := task.Sync(l, prs, since)
			out := cmd.OutOrStdout()
			for i := range appended {
				fmt.Fprintf(out, "shipped  %s  %s\n", appended[i].Task, appended[i].Reason)
			}
			if syncErr != nil {
				return syncErr
			}
			if len(appended) == 0 {
				fmt.Fprintf(out, "nothing new has merged since %s\n", since)
			}
			return nil
		},
	}
	addForgeFlags(cmd)
	return cmd
}

// newReconcileCmd is the check that must be able to fail.
func newReconcileCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "reconcile",
		Short: "report every contradiction and every omission between the records and the forge",
		Long: `reconcile is the check that must be able to fail, and it exits non-zero when it does.

It reports the records and the repository disagreeing about what exists -- a
merged pull request this board cannot attribute, a task nobody tracks, a task
accepted that the forge says never merged -- and, as warnings, the questions
for a human: work merged and unaccepted, an override that has not lapsed, a
withdrawn judgment somebody had already built on.

It exits 1 where any finding is at or above error severity, and also where it
loaded no definitions or found no headings at all. Finding nothing to check is
not finding nothing wrong, and a check that cannot fail is this project's
recurring defect.

It reads only: it writes no event, and the shipments it reasons about are
sync's to record.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := load(v)
			if err != nil {
				return err
			}
			l, err := openLog(v)
			if err != nil {
				return err
			}
			events, err := l.Read()
			if err != nil {
				return err
			}
			since, err := boundary(v, events)
			if err != nil {
				return err
			}
			prs, err := lookup(cmd.Context(), v, s, since)
			if err != nil {
				return err
			}
			headings, err := task.PlanHeadings(s.repo, s.ref, s.cfg)
			if err != nil {
				return err
			}

			found, err := task.Reconcile(task.Records{
				Defs:     s.defs,
				Headings: headings,
				Events:   events,
				Graph:    s.graph,
			}, prs)
			if err != nil {
				return err
			}

			// The load's findings are reported beside the reconciliation's
			// and read by the same ExitCode, which answers a kind it does not
			// classify as a warning: a flagged dependency line, or the cycle
			// this project's own main branch holds, must not make every
			// reconciliation red (reconcile.go, severityOf).
			all := slices.Concat(s.findings, found)
			writeFindings(cmd.OutOrStdout(), all)
			if task.ExitCode(all) == 0 {
				return nil
			}
			return refusalf("%s; the records and the repository do not agree", countBySeverity(all))
		},
	}
	addForgeFlags(cmd)
	return cmd
}

// writeFindings writes a reconciliation's report: the findings worst first,
// each on one line, then the counts.
//
// Worst first because the error-severity ones are the whole reason the verb
// exits non-zero, and a reader scanning a page of warnings for them is a
// reader who stops reading.
func writeFindings(w io.Writer, findings []task.Finding) {
	if len(findings) == 0 {
		fmt.Fprintln(w, "the records and the repository agree, and nothing is standing")
		return
	}
	sorted := slices.Clone(findings)
	slices.SortStableFunc(sorted, func(a, b task.Finding) int {
		return int(b.Level()) - int(a.Level())
	})
	for _, f := range sorted {
		fmt.Fprintf(w, "%-5s %s\n", f.Level(), f)
	}
	fmt.Fprintf(w, "\n%s\n", countBySeverity(findings))
}

// countBySeverity is the tally a reader reads first and a script greps.
func countBySeverity(findings []task.Finding) string {
	counts := map[task.Severity]int{}
	for _, f := range findings {
		counts[f.Level()]++
	}
	return fmt.Sprintf("%d findings: %d error, %d warn, %d note",
		len(findings), counts[task.SeverityError], counts[task.SeverityWarn], counts[task.SeverityNote])
}

// newCheckCmd judges one pull request.
func newCheckCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check",
		Short: "judge one pull request's body: does it name a task, and is that task claimed",
		Long: `check tests ONE pull request and nothing else.

It reads the body for a Task: trailer and asks three things of it: that it
answers at all, that every task it names is one a definition declares, and
that each of those has been started -- claimed, or already shipped or
accepted, since a follow-up naming a task that finished before the log existed
must pass or honesty fails a check that Task: none passes.

Task: none is a recorded answer and passes, and it carries the category of the
work it did instead: as a bare word it is the one-call fix for any red check,
which makes it the predicted bypass. Whether the category matches what the
pull request touched is not asked here -- that needs the pull request's file
list, which this verb is not given.

A Dependabot pull request passes: it cannot write a trailer at all.

It does NOT run the repository-wide reconciliation. A required check that
depended on every unrelated finding would make every merge wait on all of
them, and a check that cannot start blocks every merge: nothing merged in this
project for eight days because one could not.

It reads only, and never writes the log.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			src, err := required(v, "body", "a check reads one pull request's body")
			if err != nil {
				return err
			}
			data, err := readSource(src, cmd.InOrStdin())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if author := strings.TrimSpace(v.GetString("author")); isDependabot(author) {
				fmt.Fprintf(out, "%s cannot write a trailer, so this is dependency work and the check passes\n", author)
				return nil
			}

			s, err := load(v)
			if err != nil {
				return err
			}
			l, err := openLog(v)
			if err != nil {
				return err
			}
			d, err := task.FoldLog(l)
			if err != nil {
				return err
			}
			return checkBody(out, s, d.States(), string(data))
		},
	}
	flags := cmd.Flags()
	flags.String("body", "", "the file holding the pull request's body, or - for standard input")
	flags.String("author", "", "the pull request's author, so that a bot which cannot write a trailer passes")
	return cmd
}

// dependabotLogins are the spellings the forge gives Dependabot's login.
var dependabotLogins = []string{"dependabot", "dependabot[bot]", "app/dependabot"}

// isDependabot reports whether a login is Dependabot's. It is the CLI's copy
// of the question the forge lookup asks of an author it fetched, and the two
// are separate because this one reads a flag a workflow passes and that one
// reads a field the forge returned.
func isDependabot(login string) bool {
	return slices.Contains(dependabotLogins, strings.ToLower(strings.TrimSpace(login)))
}

// checkBody is the whole of the check's judgment, which is a refusal or
// nothing.
func checkBody(w io.Writer, s session, states map[string]task.State, body string) error {
	named, categories, err := task.ParseTrailer(body)
	if err != nil {
		return refusedError{err: err}
	}
	switch {
	case len(named) == 0 && len(categories) == 0:
		return refusalf("this pull request's body names no task: a body carries `Task: <id>`, or `Task: none (<the work it did instead>)`, so that naming nothing is a recorded answer rather than an omission")
	case len(named) == 0:
		fmt.Fprintf(w, "this pull request records that it did %s and no task work\n", strings.Join(categories, ", "))
		return nil
	}

	var unknown, unstarted []string
	for _, id := range named {
		if _, declared := s.defs[id]; !declared {
			unknown = append(unknown, id)
			continue
		}
		// Shipped and done satisfy this as well as a live claim does. A
		// follow-up naming a task the migration adopted has no claim to
		// show, and failing it would fail the honest body where Task: none
		// passes (plan, Task 13).
		switch s.graph.Refine(id, states) {
		case task.StatusInProgress, task.StatusShipped, task.StatusDone:
		default:
			unstarted = append(unstarted, fmt.Sprintf("%s is %s", id, statusName(s.graph.Refine(id, states))))
		}
	}
	switch {
	case len(unknown) > 0:
		return refusalf("this pull request names %s, which no definition pitmaster read declares: a body names a task the board holds, or says none with the category of the work",
			strings.Join(unknown, ", "))
	case len(unstarted) > 0:
		// "Has a claimed event" is not the test: that is satisfied by naming
		// any task anybody ever started, which would make opening a pull
		// request against a blocked task free.
		return refusalf("this pull request names work nobody has started: %s. Claiming is how a task starts, and the claim is what this check enforces",
			strings.Join(unstarted, "; "))
	}
	fmt.Fprintf(w, "this pull request names %s, and the board says the work has started\n", strings.Join(named, ", "))
	return nil
}
