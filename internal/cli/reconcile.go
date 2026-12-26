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

A shipment is derived and never asserted, and only a merge derives one: a pull
request being opened says the work exists, not that it landed.

It is idempotent against the log rather than against a high-water mark: the
pull requests a task's shipped events already name are the ones not recorded
again, so running it on a timer and again on a merge notification is safe.

Nothing un-ships. A shipment whose pull request was reverted stays, and the
revert's own pull request is the next event.

A trailer is an enrichment, never an obligation: a pull request that names no
task is simply a pull request, and sync has nothing to record for one.

Only tasks the log already holds events for are looked up. A merged pull
request naming a task nobody registered is not a registration this verb may
invent; it is what reconcile reports as naming a task on no board. One naming a
removed task is the same: nothing is recorded for it, and the run goes on. A
sync after a restore records it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			since, err := boundary(v)
			if err != nil {
				return err
			}
			prs, err := lookup(cmd.Context(), v, d.Board(), since)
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
			// What it skipped, beside what it wrote. A pull request whose body
			// moved after its merge is skipped and not refused -- one nobody
			// can attribute is no reason to leave the others unrecorded -- so
			// this is the only place the skip is visible, and reconcile is
			// what reports it as a finding that stands.
			reportEdited(out, prs)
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
		Short: "report where two assertions about the same work disagree",
		Long: `reconcile is the check that must be able to fail, and it exits non-zero when it does.

It reports DISAGREEMENT and never absence. A merged pull request whose trailer
names a task on no board is an error, because the body asserts a task the
board says does not exist -- a mistyped id, usually, or a task that was removed,
which the message says. As warnings it reports the questions for a human: work
merged and unaccepted, with who withdrew its acceptance where it had one,
criteria that moved since the acceptance pinned them, an override that has not
lapsed, a withdrawn judgment somebody had already built on, two tasks that
conflict in progress together with no override covering it.

What it does NOT report, and will not:

  - A pull request that names no task. Several independent things go on in one
    repository, and a typo fix is not a defect for having been nobody's
    scheduled task. A trailer is an enrichment somebody opted into, and the
    absence of an assertion disagrees with nothing.
  - A task completed with no pull request at all. Reconfiguring a repository's
    settings and changing a kernel's command line merge nothing, and the close
    gate has never asked for a merge.
  - A body a machine composed. A changelog line that begins "task:" is a
    release note, not a claim.

It exits 1 where any finding is at or above error severity, and also where the
log holds no task at all or only removed ones: finding nothing to check is not
finding nothing wrong.

It reads only: it writes no event, and the shipments it reasons about are
sync's to record.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, err := openLog(v)
			if err != nil {
				return err
			}
			events, err := l.Read()
			if err != nil {
				return err
			}
			since, err := boundary(v)
			if err != nil {
				return err
			}
			prs, err := lookup(cmd.Context(), v, task.Fold(events), since)
			if err != nil {
				return err
			}

			found, err := task.Reconcile(task.Records{Events: events}, prs)
			if err != nil {
				return err
			}

			writeFindings(cmd.OutOrStdout(), found)
			reportEdited(cmd.OutOrStdout(), prs)
			if task.ExitCode(found) == 0 {
				return nil
			}
			return refusalf("%s; the records and the repository do not agree", countBySeverity(found))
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
		Short: "judge the trailer one pull request carries, where it carries one",
		Long: `check tests ONE pull request and nothing else.

It checks a trailer that is PRESENT and demands none that is not. A pull
request naming no task passes with nothing reported: it is simply a pull
request, and nothing obliges one to be task work.

The judgment: a trailer that is there parses, every task it names is on the
board, each one's claim is live, and each one's prerequisites have reached
their release. A shipment or an acceptance satisfies the claim test as well as
a live claim does, since a follow-up naming a task that finished before the
log existed must pass. A removed task is not on the board, and the finding says
it was removed.

Task: none plan passes, the category saying what the merge was instead, since
the word alone says nothing about it; parentheses are for a category that holds
a comma, Task: none (plan, registry). Whether the category matches what the
pull request touched is not asked here -- that needs the pull request's file
list, which this verb is not given.

A dependency bot's pull request passes with a note, and its body is read for
nothing: a machine composed it, so a changelog line beginning "task:" is a
release note rather than a claim.

It does NOT run the repository-wide reconciliation. A required check that
depended on every unrelated finding would make every merge wait on all of
them, and one that cannot start blocks every merge there is.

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
			proposal := task.Proposal{
				Body:   string(data),
				Author: strings.TrimSpace(v.GetString("author")),
			}
			if named := strings.TrimSpace(v.GetString("pr")); named != "" {
				proposal.PR, err = task.ParsePR(named)
				if err != nil {
					return usagef("--pr names the pull request as owner/repo#number: %w", err)
				}
			}

			_, d, err := opened(v)
			if err != nil {
				return err
			}

			// The judgment is task.CheckProposal's, whole. It is the
			// normative statement of what the merge gate accepts -- it tests
			// the dependencies of every task a trailer names, which is what
			// keeps starting a blocked task from being free -- and a second
			// reading of a trailer at this layer would be a second answer to
			// drift from it.
			found := task.CheckProposal(proposal, d.Board())
			writeFindings(cmd.OutOrStdout(), found)
			if task.ExitCode(found) == 0 {
				return nil
			}
			return refusalf("the trailer this pull request carries does not read against this board: %s", countBySeverity(found))
		},
	}
	flags := cmd.Flags()
	flags.String("body", "", "the file holding the pull request's body, or - for standard input")
	flags.String("author", "", "the pull request's author, so that a machine-composed body is read for nothing")
	flags.String("pr", "", "the pull request this is, as owner/repo#number, which every finding names")
	return cmd
}
