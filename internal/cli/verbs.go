package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// newInitCmd creates the event log branch.
//
// It is the one verb that creates it, and it creates nothing else: no task and
// no file in the tracked repository. A new repository's first five minutes are
// `pitmaster init`, then the tasks (owner, 2026-12-14).
//
// The alternative considered was the first write creating the branch when none
// exists, which is what the code did. It was rejected: a board comes into
// existence once and deliberately, and a write that creates what it cannot
// find turns a mistyped --branch into a second empty board nobody asked for.
//
// It is idempotent. A log that already exists is reported as it stands and
// nothing is written, so running it twice is not a mistake somebody has to
// undo. Two inits racing is settled in the log layer, whose update-ref
// compares against an empty old value, so one of them creates the branch and
// the other is told the ref already exists (task.InitLog).
func newInitCmd(v *viper.Viper) *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "create the event log branch this repository's tasks live on",
		Long: `init creates the branch the event log lives on, and nothing else.

Every other verb opens that branch and none of them creates it: an absent log
and an empty one are different facts, and a verb that created the log it could
not find would turn the first into the second.

It writes no task and no file in the tracked repository. Everything about a
task -- its id, its title, its tags, what it depends on and what finishing it
means -- lives on this branch and is written only by pitmaster's own verbs.

Running it on a repository that already has a log reports the log and writes
nothing.

It refuses, exit 1, in a clone that has heard origin publish a board on this
branch and has not taken it. A log created there would share no commit with the
published one, push would refuse it, and nothing merges two logs: pull is the
verb that takes the board. It asks the remote-tracking ref and no network, so a
board published since this copy last fetched is one it cannot see.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			repo, branch := v.GetString("repo"), v.GetString("branch")
			ref := task.BranchRef(branch)
			if l, err := task.OpenLog(repo, ref); err == nil {
				fmt.Fprintf(cmd.OutOrStdout(), "the log is already on %s, at %s\n", branch, l.Tip())
				return nil
			} else if !errors.Is(err, task.ErrRefMissing) {
				return err
			}
			l, err := task.InitLog(repo, ref)
			if err != nil {
				return fmt.Errorf("creating the log on %s: %w", branch, err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "created the log on %s, at %s\n", branch, l.Tip())
			return nil
		},
	}
}

// newStartCmd starts a task and hands back its brief.
func newStartCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "start <id>",
		Short: "start a task, and print its brief",
		Long: `start records that this actor has taken up a task.

The gate refuses a task the board does not hold, one already accepted, one that
was removed, one nobody has written criteria for, one whose dependencies are not
done, one that conflicts with a task in progress, and one somebody else is
already working on. Every refusal it raised is printed with the name an override
records it under.

Work that has merged is accepted by starting it and closing it, and a conflict
does not hold that start: the work is finished, so taking it over to accept it
puts nobody in the same code. status and reconcile say while it lasts that the
two are in progress together.

A start that lands prints the task's brief, which is what show prints: a
re-dispatched implementer is never locked out of a brief by the claim it
already made.

--force <why> waives every refusal standing at that moment and records each one
by name, with that reason, as its own event in the log beside the start. The
reason is the flag's value, so a force always carries one. A --force on a start
the gate refuses nothing about is an error: there would be nothing to override,
and a flag that recorded nothing would read as an override the log holds.

It does not waive unadded, accepted or removed, and a start of such a task is
refused with the flag exactly as it is without it. A task the board does not
hold is not a judgment anybody can take an exception to, and the way past is add
-- the one act that makes a task exist. A task already accepted has no work to
take up, and the way past is retract, which is what withdraws an acceptance. A
removed one is work nobody is to do, and the way past is restore, which says
somebody will.

Only a dependency's override reaches a later act. Forcing past blocked or
undeclared settles that the work goes ahead without that task, so the close finds
it covered. Every other fact is how things stood when somebody acted, and is asked
again: a start forced past "nobody wrote down what finishing this means" still
meets that refusal at the close, because writing them is what was expected in
between, and one forced past a conflict covers that start alone. Stopped and taken
up again while the other task is in progress, it is refused again. The brief this
prints says which each override that still stands is.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			force, err := forced(cmd)
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			waived, startErr := task.Start(l, d, id, who, force)
			if startErr != nil {
				return startErr
			}
			after, err := task.FoldLog(l)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			override(out, d.Board(), id, waived, force)
			fmt.Fprintf(out, "started %s\n\n", id)
			writeBrief(out, after.Board(), id)
			return nil
		},
	}
	addForceFlag(cmd)
	return cmd
}

// newStopCmd gives a claim up.
func newStopCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stop <id>",
		Short: "give up a claim, so that somebody else can take the task up",
		Long: `stop frees a claim, so a dead agent is not a reason to force.

It withdraws the claim and nothing else, and the task is back in the queue. A
task whose work had already merged is not: it stays merged, and waits to be
accepted or reworked. Where its acceptance was withdrawn, stop says by whom and
why. Withdrawing an acceptance is the retract verb.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			why, err := required(v, "reason", "giving up a claim records why")
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			if err := task.Stop(l, d, id, who, why); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			st := d.Board().State(id)
			if !st.Merged {
				fmt.Fprintf(out, "%s is back in the queue: %s\n", id, why)
				return nil
			}
			fmt.Fprintf(out, "%s is still merged, and waits to be accepted or reworked: %s\n", id, why)
			if st.Withdrawal != nil {
				fmt.Fprintf(out, "its acceptance was %s\n", st.Withdrawal)
			}
			return nil
		},
	}
	cmd.Flags().String("reason", "", "why the claim is given up (PITMASTER_REASON)")
	return cmd
}

// newRecordCmd writes results for a task that stays in progress.
func newRecordCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "record <id>",
		Short: "record a result for an acceptance criterion, the task staying in progress",
		Long: `record answers acceptance criteria as they are answered, one act at a time.

A result is recorded when it happens rather than assembled at the end: one
assembled at close time is a claim about runs whose output nobody still has,
against trees that have since moved, while one recorded as it happens names
the tree it actually ran against.

-f reads the file close -f reads, holding results: and no task -- the id on
the command line is what says which:

  results:
    - criterion: migration
      tree: 9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc
      data:
        exit: 0
        tail: |
          ok  ./internal/store  0.42s

-f - reads standard input, and --attest <criterion>=<text> is the short form
for one a command does not settle. Pointed at one a command could settle, it
answers the criterion and warns on standard error: the record will read exactly
as a run would have left it, and this is the one moment anything knows
otherwise.

It refuses a task nobody is working on, as unclaimed. A result is recorded
against work somebody is doing, which is the question close asks first, and two
verbs that read the same file must not disagree about the claim they read it
under. Start the task, or --force <why> past it -- which waives recording an
answer against unheld work and not accepting it, so the close asks again.

It refuses a task already accepted, as accepted, and no --force waives that: a
result recorded there would replace an answer the acceptance was judged on.
retract withdraws the acceptance, and the task takes results again after it, one
for every criterion before it can be closed. A removed task is refused the same
way, as removed, and restore is the way past.

Nothing else is refused. A result names a criterion the task declares, says
something, and names a tree the repository holds if it names one at all;
holding an answer back would make the honest act the awkward one, and what the
answers add up to is the acceptance gate's question. Recording the same
criterion twice is not an error either: the later answer is the one the gate
reads and the earlier one stays in the log, a criterion that failed on Monday
and passed on Wednesday being a true account of what happened.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			// Read before the log, as criteria does: a malformed call must not
			// spend a read on a typo.
			results, attested, err := answers(cmd, v)
			if err != nil {
				return err
			}
			if len(results) == 0 {
				return usagef("record writes the results it is given, and none was given:" +
					" -f names a file stating them, and --attest states one on the command line")
			}
			force, err := forced(cmd)
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			waived, err := task.Record(l, d, id, who, results, force)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			override(out, d.Board(), id, waived, force)
			fmt.Fprintln(out, recording(d.Board(), id, results))
			warnAttested(cmd.ErrOrStderr(), d.Board(), id, attested)
			return nil
		},
	}
	addResultFlags(cmd)
	addForceFlag(cmd)
	return cmd
}

// newCloseCmd accepts a task against its criteria.
func newCloseCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "close <id>",
		Short: "accept a task against its criteria, recording the rest of the evidence",
		Long: `close records a task accepted, with an answer to every criterion it carries.

-f reads the file record reads, so close -f is shorthand for recording the
rest and accepting in one act: the two verbs differ only in what they do when
the last criterion is answered. A criterion record already answered needs no
answer here, and a close carrying nothing at all is the ordinary end of a task
whose results were recorded as they happened.

An answer recorded before the task's latest retract is none: the acceptance
given on it was withdrawn, and each criterion is refused as uncovered until it
is answered again, by record or here.

The results are recorded and not produced: pitmaster runs no command. A close
supplies the result of a run that already happened, against the tree it
happened on.

  results:
    - criterion: migration
      tree: 9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc
      data:
        exit: 0
        tail: |
          ok  ./internal/store  0.42s

-f - reads standard input, and --attest <criterion>=<text> is the short form
for one a command does not settle. Pointed at one a command could settle, it
answers the criterion and warns on standard error: the record will read exactly
as a run would have left it, and this is the one moment anything knows
otherwise.

There is no --reason here, as there is none on start or record. What an
acceptance says is the results beside it, and prose about one belongs against
the criterion it is about, which is what --attest is: a note filed loose beside
them would be a second account of the same thing, readable only by somebody who
knew to look for it. --force carries its own reason, because what it records is
not the acceptance but the exception.

--force <why> waives every refusal standing at that moment -- a criterion
nothing answers, a dependency that is not done, a task nobody holds -- and
records each by name as its own event beside the acceptance. A dependency this
task's start was forced past is already covered, so a close does not meet the
same dependency twice; everything else this gate asks is its own judgment and is
asked here whatever an earlier act waived.

It does not waive accepted. A task already done has nothing left to accept, so a
second close is refused with or without the flag and writes nothing: retract is
what withdraws an acceptance, and the task can be closed again after it. Nor
does it waive removed: restore puts the task back on the board, where it can be
started and closed.

Nothing here judges an answer. exit: 0 is as acceptable to the gate as exit:
1, and what checks the answers is a person reading them before closing.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			results, attested, err := answers(cmd, v)
			if err != nil {
				return err
			}
			force, err := forced(cmd)
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			waived, err := task.Close(l, d, id, who, results, force)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			override(out, d.Board(), id, waived, force)
			fmt.Fprintln(out, acceptance(d.Board(), id, results))
			warnAttested(cmd.ErrOrStderr(), d.Board(), id, attested)
			return nil
		},
	}
	addResultFlags(cmd)
	addForceFlag(cmd)
	return cmd
}

// addResultFlags gives a verb that records results the two forms a result is
// stated in, so that `record` and `close` read the same file and the same
// short form.
func addResultFlags(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringP("file", "f", "", "a file stating the results: list, or - for standard input")
	flags.StringArray("attest", nil, "<criterion>=<what was attested>, repeatable")
}

// attestKey is the key an --attest result files its text under. The map is
// never interpreted, so this is a convention for a reader rather than a field
// (event.go, Result.Data).
const attestKey = "attest"

// answers is the results an act records: the file -f names, then every
// --attest in the order it was given. The criteria that second half answers
// come back beside them, named, because which flag an answer arrived through
// is a fact about the invocation that nothing written down can carry
// (warnAttested).
//
// There is one way to state a result and it is the file; --attest is not a
// second one, but the one-criterion short form of it, and the design's own
// example of a result that no command settles is an `attest:` key inside data.
// A verb with two flags that read the same thing differently is the defect
// this project keeps finding, which is why --evidence is gone rather than kept
// beside -f.
//
// --attest is read off the command rather than through viper, for the reason
// define.go's repeated states: viper renders a repeated flag as `[a,b]` and
// reads it back as comma-separated values, and an attestation is prose, where
// a comma is ordinary. Through viper, `--attest "diff=read it, and signed
// off"` came back as two flags, the second of which names no criterion.
func answers(cmd *cobra.Command, v *viper.Viper) ([]task.Result, []string, error) {
	var (
		// results is every answer the act records, and attested names the
		// criteria the flag answered: a subset, by name.
		results  []task.Result
		attested []string
	)
	if src := strings.TrimSpace(v.GetString("file")); src != "" {
		read, err := readResults(src, cmd.InOrStdin())
		if err != nil {
			return nil, nil, err
		}
		results = read
	}
	specs, err := repeated(cmd, "attest")
	if err != nil {
		return nil, nil, err
	}
	for _, spec := range specs {
		name, text, found := strings.Cut(spec, "=")
		name = strings.TrimSpace(name)
		switch {
		case !found:
			return nil, nil, usagef("--attest reads <criterion>=<what was attested>, and %s names no criterion", task.Shown(spec))
		case name == "":
			return nil, nil, usagef("--attest %s names no criterion", task.Shown(spec))
		case strings.TrimSpace(text) == "":
			return nil, nil, usagef("--attest %s attests nothing, and a result may not say nothing", task.Shown(spec))
		}
		results = append(results, task.Result{
			Criterion: name,
			Data:      map[string]any{attestKey: strings.TrimSpace(text)},
		})
		attested = append(attested, name)
	}
	return results, attested, nil
}

// warnAttested says that --attest answered a criterion a command could have
// settled. It names each such criterion, the command that could have settled
// it, and what the record will and will not show.
//
// This is the one place the distinction is available. A reading of the log
// cannot report how a criterion was settled and must not try: the only
// evidence of it sits in a result's data, which the design declares free-form
// and uninterpreted, so keying on `attest`, `exit` or `tail` there would
// privilege the keys that design un-privileged on purpose and would still
// answer wrongly, a file written by hand carrying `attest` as readily as a
// runner does (design, "Demonstrated, or asserted"). What record and close
// know is not a key but the FLAG the answer arrived through: a fact about the
// invocation, which privileges nothing and which nothing written down can
// carry. Said here or nowhere.
//
// It is a warning and never a refusal, and nothing about the write changes.
// Attesting a command-settled criterion is sometimes the only honest answer --
// the command is broken, the environment it ran in is gone -- and a refusal
// would push whoever met it to drop the `command` from the definition instead,
// which hides the obligation rather than the shortcut and costs every later
// reader the word `obligation` carries (owner, 2026-12-18).
//
// -f does not warn, and the flag is why. A file carries data this tool never
// reads, so the only thing detectable about an answer stated in one is that it
// answers a command criterion -- which is the act the design asks for, a run
// recorded when it happened against the tree it ran on. A warning that fires
// on the honest act is one nobody reads, and reading an `attest` key out of
// the file to tell the two apart is the thing forbidden above. That leaves a
// mild incentive to state an attestation in a file to go unremarked, which is
// accepted: this is a nudge at an honest moment and not enforcement, and the
// dodge costs more than running the command would.
//
// record and close word it identically, and share this. One fact about one
// flag; what the verb then does with the answer is not what the warning is
// about, and one fact spelled two ways is the drift this package refuses
// everywhere else.
func warnAttested(w io.Writer, b task.Board, id string, attested []string) {
	def, declared := b.Def(id)
	if !declared {
		return
	}
	commanded := make([]task.Criterion, 0, len(attested))
	seen := make(map[string]bool, len(attested))
	for _, name := range attested {
		if seen[name] {
			// One call may answer a criterion twice, the later answer being
			// the one the gate reads. The warning is about the criterion, so
			// naming it twice would report one shortcut as two.
			continue
		}
		seen[name] = true
		c, found := def.Criterion(name)
		if found && c.Obligation() == task.CommandObligation {
			commanded = append(commanded, c)
		}
	}
	if len(commanded) == 0 {
		return
	}
	// The criterion's name is constrained and prints as it stands; the command
	// is free-form and goes through Whole, unbounded, for brief.go's reason --
	// a command cut at the bound cannot be run, and this message is read by
	// somebody deciding whether to run it (task/status.go, THE RULE).
	width := 0
	for _, c := range commanded {
		width = max(width, len(task.Safe(c.Name)))
	}
	fmt.Fprintf(w, "pitmaster: warning: --attest answered %s a command could have settled,"+
		" and pitmaster runs no command:\n", count(len(commanded), "criterion", "criteria"))
	for _, c := range commanded {
		fmt.Fprintf(w, "  %-*s  $ %s\n", width, task.Safe(c.Name), task.Whole(c.Command))
	}
	fmt.Fprintf(w, "  the record will show each answered, exactly as a run would have left it,"+
		" with the attestation in its data, where history %s prints it\n", defined(b, id))
	fmt.Fprint(w, "  it will not show that nothing ran: a result's data is free-form,"+
		" pitmaster reads nothing inside it, and no reading tells such an answer from one a run produced\n")
	fmt.Fprint(w, "  attest where that is the honest answer, as a broken command or a vanished environment makes it,"+
		" and otherwise run it and record what it said against the tree it ran on\n")
}

// recording is what a record that landed says: how many results, which task,
// and every criterion by the name a result answers it under.
func recording(b task.Board, id string, results []task.Result) string {
	return fmt.Sprintf("recorded %s for %s: %s",
		count(len(results), "result", "results"), defined(b, id), answered(results))
}

// acceptance is what a close that landed says.
//
// A close that carried no result of its own names none: its answers were
// recorded as they happened, which is the flow record exists for, and a line
// reporting "0 results" would read as an acceptance that answered nothing.
func acceptance(b task.Board, id string, results []task.Result) string {
	if len(results) == 0 {
		return "accepted " + defined(b, id)
	}
	return fmt.Sprintf("accepted %s, recording %s: %s",
		defined(b, id), count(len(results), "result", "results"), answered(results))
}

// answered lists the criteria a set of results answers. The names come from a
// file, so they go through Safe like every other value from outside this
// process -- the task layer has already refused any that no criterion of the
// task declares, but the refusal is what prints them, not this.
func answered(results []task.Result) string {
	names := make([]string, 0, len(results))
	for _, r := range results {
		names = append(names, task.Safe(r.Criterion))
	}
	return strings.Join(names, ", ")
}

// newRetractCmd withdraws an acceptance.
func newRetractCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "retract <id>",
		Short: "withdraw an acceptance, without cascading",
		Long: `retract withdraws a judgment that no longer stands.

It takes the answers with it. Every criterion has to be answered again before
the task can be closed, the ones the reason does not touch included, and show
says answered: false of each until then. What was recorded stays in the log,
where history prints it.

It does not cascade. A dependent whose own work had already started is
reported and left exactly as it is: whether that work has to be redone is a
judgment for a person, and a program that un-accepted a chain of tasks would
be taking it.

A task it conflicts with is reported too, where that one is in progress and this
one goes back to being so. The two are then in progress together with nobody
having forced it, and status, show and reconcile say so until one of them is
not: stop gives one of them back.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			why, err := required(v, "reason", "withdrawing a judgment records why it no longer stands")
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			r, err := task.Retract(l, d, id, who, why)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "withdrew the judgment on %s: %s\n", r.Task, why)
			reported(out, "these had already started on it, and nothing was done to them:", r.Dependents)
			reported(out, "it is in progress again beside these, which it conflicts with:", r.Beside)
			return nil
		},
	}
	cmd.Flags().String("reason", "", "why the judgment no longer stands (PITMASTER_REASON)")
	return cmd
}

// reported lists the tasks a retraction leaves for a person to decide about,
// under what they have in common, and is nothing where there are none.
func reported(w io.Writer, heading string, tasks []task.Dependent) {
	if len(tasks) == 0 {
		return
	}
	fmt.Fprintln(w, heading)
	for _, t := range tasks {
		fmt.Fprintf(w, "  %s  %s  %s\n", t.Task, statusName(t.Status), t.Claimant)
	}
}

// newRemoveCmd takes a task off the board.
func newRemoveCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove <id>",
		Short: "take a task nobody will do off the board, keeping its history",
		Long: `remove records that nobody is going to do a task.

The task leaves the totals, the percentage, the flood bar and the groups, where it
would otherwise count as unfinished for ever, and status says how many were
removed. Nothing is erased: what the task is and everything that happened to it
stay in the log, where show and history read them, and restore puts it back.

It is for a task nobody has begun. It is refused, exit 1, for one that

  - is in progress: stop gives up the claim first;
  - has been accepted, that being work that happened, which taking it off the
    board would hide. retract is what withdraws an acceptance;
  - has had work merge, whatever its state is now. That happened too, nothing
    withdraws it, and the task stays on the board;
  - is removed already;
  - something on the board depends on, naming every such task: they would wait
    on it for ever. undepend drops the edge, or remove them first.

A conflict does not hold one here, since nothing waits on the task for it.

There is no --force here. Merged work has no way off the board, and what gets
past any of the others is an act of its own.

A removed task takes no start, no result and no close, and nothing may come to
depend on it or conflict with it. The verbs that say what a task is -- depend,
undepend, unconflict, criteria, tag and untag -- still work on it.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			why, err := required(v, "reason", "removing a task records why nobody will do it")
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			if err := task.Remove(l, d, id, who, why); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed %s from the board: %s\n", defined(d.Board(), id), why)
			return nil
		},
	}
	cmd.Flags().String("reason", "", "why nobody will do the task (PITMASTER_REASON)")
	return cmd
}

// newRestoreCmd puts a removed task back on the board.
func newRestoreCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "restore <id>",
		Short: "put a removed task back on the board",
		Long: `restore undoes a remove, as its own recorded act.

The task goes back where its definition says: a draft where nobody has written
criteria, blocked where something it depends on is not done or something it
conflicts with is in progress, and ready otherwise. Its title, tags, criteria,
dependencies and conflicts, and every result recorded against it, are as they
were.

It is refused, exit 1, for a task that was not removed, and for one that depends
on a task still removed, naming every such task: it would wait on them for ever.
Restore those first, or drop the edge with undepend, which works on a removed
task.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			why, err := required(v, "reason", "restoring a task records why somebody will do it after all")
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			if err := task.Restore(l, d, id, who, why); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "restored %s to the board: %s\n", defined(d.Board(), id), why)
			return nil
		},
	}
	cmd.Flags().String("reason", "", "why somebody will do the task after all (PITMASTER_REASON)")
	return cmd
}

// newStatusCmd renders the board.
func newStatusCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "render the board: how fresh it is, the flood bar, every group, and with --detail every task",
		Long: `status renders what the log says, and exits non-zero where it cannot read it.

A missing log is not an empty board. An absent log and an empty log are
different facts, and a clean board printed for the first is the most
convincing lie this tool could tell, so a log the repository does not hold is
an error and nothing is printed.

It renders for a person by default, and what it renders is the summary: how
much of the work is accepted, as a count and as the flood bar, and where the
rest of it stands; how fresh the board is; a row for every group; and the work
that has merged with nobody having accepted it. --detail adds the board itself
under that, a line for every task beneath its group. Those are asked for
because they are the part that grows with every task the board gains, and the
summary is what this is run for.

A group's row is a cell for every task in it, drawn with the mark of the task's
status, so a row says how much of the group is accepted and what the rest is
waiting on. The legend under the rows names the marks the board draws. A row is
given sixty cells, and where any group holds more tasks than that every group
is drawn at one coarser scale, a whole number of tasks to the cell, which the
legend states. A status that holds a task keeps a cell at any scale.

A task is ready where a start of it would not be refused. One is blocked by a
dependency that is not done or by a task in progress that it conflicts with, and
its row under --detail says which: "waits on" the first, "conflicts with" the
second. In the YAML they are blocked_on and blocked_by_conflict. Where two tasks
that conflict are in progress together the row of each says "in progress beside"
the other, which is in_progress_beside.

Which of the ready tasks to start is next's to say: it knows their priorities,
and which two of them conflict.

--color says whether the marks are drawn in color: always, never, or auto,
which is the default and colors a board written to a terminal and no other.
NO_COLOR set to anything turns auto off, and so does a TERM of dumb. Accepted
is green, shipped magenta, in progress yellow, ready blue, blocked red, as is
a task with no definition, and a draft is faint. A color says nothing its mark
does not, so a board piped to a file or pasted into an issue says as much.

A removed task is in no count, no percentage, no bar and no group. Where any
were removed a line of the summary says how many, and --detail lists them under
it with the reason each was removed for.

The flood bar is a picture, not data, so --output yaml is what a caller reads:
every task the log holds, flat and in id order, with its own tags, the state
the log says it is in and the counts. It carries every task whether or not
--detail is given, a caller having asked for the tasks by asking for it. A
removed task is there too, as state: removed, and is counted in totals.removed
and in no other total.

--tag <key>=<value> narrows the board to the tasks carrying that tag,
repeatable and ANDed. It names which tasks are being asked about rather than
how they are laid out, so it applies to both renderings and the counts are the
counts of what was asked for. A dependency outside the selection is still
reported as what holds a task: what the board was narrowed to does not change
what the log says.

--group-by names the tag the rows are grouped by, and is "unit" by default: a
unit is a tag like any other, so the board groups by any of them.

--group names the groups to render, in the order to render them, and is the
only place that list comes from: a group nothing carries the tag for yet has no
task to derive it from, and deriving the list would quietly lose it. A group a
task names and --group does not is rendered after the named ones.

Both of those shape the picture, so neither goes with --output yaml: the YAML
carries every task's tags and a caller groups them whichever way it needs.

It says how fresh the board is, in two lines under the headline and in both
renderings, because a board whose freshness is invisible is trusted exactly
when it is wrong. The first is where this copy stands against origin and the
second is where sync's last shipment sits in the log.

Neither costs a network call, and the first says so: it is read from the
remote-tracking ref, so it reports what this copy LAST HEARD origin held rather
than what origin holds now, and every line of it that makes a claim about
origin's content says "as this copy last heard". Reading the live tip would
take a fetch, and no verb that reads state reaches the network: this one is run
constantly, often with no remote in reach and no credentials to hand. pull is
what makes the answer current; push is what makes this copy's events origin's.

The second is a position and never an age. An event carries no clock, and a
sync that found nothing new wrote nothing at all, so neither when sync last ran
nor how long ago is anywhere in the log. What is in it is how many shipments
the log holds and where the last of them sits, "3 shipments, the last at event
19 of 23". To date one, read the commit that appended it: git log on the log
branch.

Narrowing the board with --tag does not narrow this. It is about the log and
the branch rather than about any task on it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts, err := boardOpts(cmd, v)
			if err != nil {
				return err
			}
			l, err := openLog(v)
			if err != nil {
				return err
			}
			events, readErr := l.Read()
			if readErr != nil && len(events) == 0 {
				return readErr
			}
			// Read for a log that is not whole as well, which is the board this
			// line matters most on: a copy somebody is repairing by hand is the
			// one most likely to be the copy nothing has published.
			//
			// A failure here is joined to readErr rather than returned over it.
			// readErr is the message that names the commit to undo, and losing
			// it would answer a hand-made commit with a git error about a ref --
			// which is the shape the log layer joins for too (log.go, Push).
			opts.Freshness, err = task.ReadFreshness(l, events)
			if err != nil {
				return errors.Join(readErr, err)
			}
			// A log holding something this binary will not read, whose rest is
			// whole, is rendered anyway: one hand-edited object must not cost
			// the whole board, and the person repairing a log by hand is the one
			// who needs to see what it holds. The call still fails, so that
			// nothing automated takes a board read around a refusal for a board
			// read whole.
			//
			// readErr is returned and not printed here. main prints what Run
			// returns, so printing it as well put the whole refusal on the
			// screen twice; returning it alone also puts it AFTER the board,
			// which is what the guide says this verb does.
			if err := task.Render(cmd.OutOrStdout(), task.Fold(events), opts); err != nil {
				return err
			}
			return readErr
		},
	}
	flags := cmd.Flags()
	addOutputFlag(cmd, task.OutputText)
	flags.StringArray("tag", nil, "<key>=<value> a task must carry, repeatable and ANDed")
	flags.String("group-by", task.DefaultGroup, "the tag key the board is grouped by (PITMASTER_GROUP_BY)")
	flags.StringArray("group", nil, "a group to render, repeatable, in the order given")
	flags.Bool("detail", false, "list every task under its group, below the summary (PITMASTER_DETAIL)")
	flags.String("color", colorAuto,
		fmt.Sprintf("draw the marks in color: %s, %s or %s (PITMASTER_COLOR)", colorAuto, colorAlways, colorNever))
	return cmd
}

// newNextCmd lists what to start.
func newNextCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "next",
		Short: "list the tasks to start now, the first to start on top",
		Long: `next answers what to start. Whoever has a free slot starts the first line:

  pitmaster next --limit 1

A task is listed where start would let it through: its dependencies are done, its
criteria are written, nobody holds it, it is not done or removed, and nothing it
conflicts with is in progress. next and start ask one function, so what the one
lists the other takes. The exception is work that has merged. start lets somebody
take that over to accept it, and next leaves it out, there being nothing to do.
It is named under the list where a task waits for its acceptance, if that task is
more urgent than everything listed or waits for nothing else: take it up with
start and accept it with close. The line says what waits, who withdrew an earlier
acceptance and why, as the work may have to be reworked first, and where there
are no criteria, which both verbs ask for.

The list can be started as a whole. Of two startable tasks that conflict, the one
that sorts first is on it, and the other is under it, by name, with the task that
keeps it off.

A task gives way to a more urgent one it conflicts with even where that one is
not on the list, as long as nothing but conflicts keeps it off: with work in
progress, or with a task above it on the list. Started now, the lesser one would
hold it up when that work ends. It is under the list too, so the list can be
empty though a task could start. Between equal priorities nobody gives way like
this, nor does anybody to a task held by work that cannot be accepted yet,
because it has no criteria or itself waits for a task that is not done. start
takes a task that gives way with nothing to force, and its brief says what it
holds up.

The order is by priority, the highest first, and among equals by when the board
got the task. A task that others wait for counts as the highest among itself and
every unfinished task waiting for it, directly or through others, so an urgent
task is not held up behind something nobody marked urgent. A task that conflicts
with work in progress waits for whatever that work waits for. The number on the
line is the one it sorts by. Where that is not its own, the line says whose it is
and what its own is.

--limit <n> lists that many at most. --tag <key>=<value> lists the tasks carrying
that tag, repeatable and ANDed. It narrows the list and nothing else: conflicts
and priorities are judged over the whole board, so two callers each asking for a
unit of their own are never handed two tasks that conflict.

With nothing to start the list is empty, the call still exits 0, and what is
printed instead is what holds the tasks nearest to a start: who is working on
them, what they wait for, or that nobody has written their criteria.

A task whose start somebody forced past a dependency, and then stopped, is listed
where start would let it through again, though the board calls it blocked. The
line says what it is past.

The list ends with how fresh the board is, in status's two lines. Two copies of
the board can each be told to start one task: pull first, and push after a start.
Two starts through one repository cannot both land, and the one that lost runs
next again.

--output yaml is the same list for a program: tasks, left_out, unaccepted and
held, the tasks of the first three with their priority, effective_priority and
inherited_from. It writes nothing and needs no actor.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts, err := nextOpts(cmd, v)
			if err != nil {
				return err
			}
			l, err := openLog(v)
			if err != nil {
				return err
			}
			// A log that does not read whole lists nothing, where status renders
			// what it can. That is a report, and this is acted on.
			events, err := l.Read()
			if err != nil {
				return err
			}
			opts.Freshness, err = task.ReadFreshness(l, events)
			if err != nil {
				return err
			}
			return task.WriteNext(cmd.OutOrStdout(), task.Fold(events), opts)
		},
	}
	addOutputFlag(cmd, task.OutputText)
	cmd.Flags().StringArray("tag", nil, "<key>=<value> a listed task must carry, repeatable and ANDed")
	cmd.Flags().Int("limit", 0, "the most tasks to list, all of them by default")
	return cmd
}

// nextOpts reads what one call of next asks for. The limit is read off the flag:
// one left in an environment would cut every list short, with nothing to say so.
func nextOpts(cmd *cobra.Command, v *viper.Viper) (task.NextOpts, error) {
	out, err := output(v)
	if err != nil {
		return task.NextOpts{}, err
	}
	tags, err := tagged(cmd)
	if err != nil {
		return task.NextOpts{}, err
	}
	limit, err := cmd.Flags().GetInt("limit")
	if err != nil {
		return task.NextOpts{}, fmt.Errorf("reading --limit: %w", err)
	}
	if limit < 1 && cmd.Flags().Changed("limit") {
		return task.NextOpts{}, usagef("--limit is how many tasks to list, and %d is none", limit)
	}
	return task.NextOpts{Output: out, Tags: tags, Limit: limit}, nil
}

// tagged reads the tags a verb narrows the board to.
//
// Two values for one key select nothing at all, every task carrying one value per
// key, so the pair is refused rather than answered with an empty board (define.go,
// pairs).
func tagged(cmd *cobra.Command) ([]task.Tag, error) {
	asked, err := repeated(cmd, "tag")
	if err != nil {
		return nil, err
	}
	tags, err := pairs(asked, "--tag")
	if err != nil {
		return nil, err
	}
	return task.TagsOf(tags), nil
}

// The answers --color takes.
const (
	colorAuto   = "auto"
	colorAlways = "always"
	colorNever  = "never"
)

// colorFor decides whether the board is drawn in color.
//
// Left to itself it colors a board a terminal will draw and no other: a file,
// a pipe and a pasted board get the marks alone, which say everything the
// colors do. NO_COLOR set to anything is the convention for a person who wants
// none anywhere, and a terminal that calls itself dumb draws none. Told
// outright, it does as it is told, whatever those say: the flag and
// PITMASTER_COLOR are this tool's own, and the nearer instruction.
//
// The terminal and the environment are handed in, so that what this decides
// can be asked without either.
func colorFor(when string, terminal bool, env func(string) string) (bool, error) {
	switch when {
	case colorAlways:
		return true, nil
	case colorNever:
		return false, nil
	case colorAuto:
		return terminal && env("NO_COLOR") == "" && env("TERM") != "dumb", nil
	default:
		return false, usagef("--color is %q, %q or %q, and %q is none of them",
			colorAuto, colorAlways, colorNever, when)
	}
}

// isTerminal reports whether what the board is written to is a terminal.
//
// A character device is what it asks for, which is every terminal and a few
// things besides, /dev/null among them. Coloring a board nobody reads costs
// nothing, and the question is answered without a dependency to ask it.
func isTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// boardOpts is the rendering status was asked for, the tasks it was asked
// about, and the grouping the picture takes.
//
// A grouping asked for alongside the rendering that is not grouped is refused
// here. Reading a flag the call cannot act on, and acting anyway, is how a
// caller learns that pitmaster ignored half of what it said. The default
// grouping is not a request, so `--output yaml` on its own is fine; naming
// another tag, or any group, is an instruction the YAML cannot carry out.
//
// --tag is not in that refusal, and the difference is the one that matters: a
// grouping is a lens over the same tasks, which a caller of the flat YAML
// applies itself, while a selection is a different question -- which tasks
// carry this -- whose answer a caller would otherwise reimplement, ANDing
// included. Both renderings answer it.
//
// --detail is not in it either. It asks for the tasks, and the YAML holds
// every one of them, so there it is a request already met rather than one
// ignored. Nor is --color, which says how a picture is drawn where there is
// one: it is a preference a person sets once, in the environment, and the YAML
// is the same document under any of its answers.
func boardOpts(cmd *cobra.Command, v *viper.Viper) (task.RenderOpts, error) {
	out, err := output(v)
	if err != nil {
		return task.RenderOpts{}, err
	}
	tags, err := tagged(cmd)
	if err != nil {
		return task.RenderOpts{}, err
	}
	color, err := colorFor(strings.TrimSpace(v.GetString("color")), isTerminal(cmd.OutOrStdout()), os.Getenv)
	if err != nil {
		return task.RenderOpts{}, err
	}
	opts := task.RenderOpts{
		Output: out,
		Tags:   tags,
		Group:  strings.TrimSpace(v.GetString("group-by")),
		Groups: v.GetStringSlice("group"),
		Detail: v.GetBool("detail"),
		Color:  color,
	}
	if out == task.OutputYAML && (opts.Group != task.DefaultGroup || len(opts.Groups) > 0) {
		return task.RenderOpts{}, usagef(
			"--group-by and --group shape the board a person reads, and %q is not grouped:"+
				" every task in it carries its own tags, so a caller groups them whichever way it needs",
			task.OutputYAML)
	}
	return opts, nil
}

// newGraphCmd writes the board's dependency graph, and writes nothing to the
// log.
func newGraphCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "graph",
		Short: "write the dependency graph, as Mermaid or Graphviz DOT",
		Long: `graph writes what waits on what, in a language something else draws.

It is the one rendering that answers that. The board reports what holds each
task a row at a time -- "waits on db-schema" -- and show goes one edge deep
from one task; a reader assembling a chain out of either is doing by hand what
a renderer does in a second.

The graph comes from the log, like every other reading. Nothing parses
anything, and nothing in the repository's files is consulted: the edges are the
dependencies depend and undepend wrote. A removed task is left out, and the
edges it holds with it.

Two tasks that conflict are joined by a broken line with no arrow, neither going
first, and where the graph holds one a comment says what the line means.

--language is mermaid, the default, or dot. It is a language and not a
rendering, which is why this verb has no --output: yaml and text are two
readings of one document, while Mermaid and DOT have their own grammars and
their own renderers, and the one environment variable every rendering verb
shares must not quietly choose this one's language too. Mermaid is the default
because it draws in any Markdown viewer with nothing installed.

Each node reads as the task's id and the state the board reports for it -- the
board's own word for it, never a color: a color is a second vocabulary for
state, and the two grammars spell one differently. An arrow points
from a task to what it waits on, and the document says so in a comment, because
both conventions are in use and the wrong one reads the whole picture
backwards.

A dependency cycle is drawn as it stands, and named in a comment. Writing an
edge that closes a loop is refused, so one reaches a board only through a log
written by something else, and the fold then holds every task in the loop
rather than failing: a board pitmaster will not render is a board nobody can
repair.

A log that is not whole is refused outright, where status prints the board it
could read. A graph's whole content is its edges, and an event that would not
decode can leave a node drawn and false -- waiting on nothing, or startable --
with nothing in the picture to say so.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			lang, err := language(v)
			if err != nil {
				return err
			}
			_, d, err := opened(v)
			if err != nil {
				return err
			}
			return task.WriteGraph(cmd.OutOrStdout(), d.Board(), lang)
		},
	}
	cmd.Flags().String("language", string(task.GraphMermaid),
		fmt.Sprintf("the graph language to write: %s or %s (PITMASTER_LANGUAGE)",
			task.GraphMermaid, task.GraphDOT))
	return cmd
}

// language reads the graph language the caller asked for.
//
// It is read and refused here for the reason output is: WriteGraph refuses one
// it does not have as well, and reaching that refusal would spend a log read on
// a typo. An empty value is refused along with the rest rather than falling
// back to the default, which is what the flag is declared with.
func language(v *viper.Viper) (task.GraphLanguage, error) {
	switch lang := task.GraphLanguage(strings.TrimSpace(v.GetString("language"))); lang {
	case task.GraphMermaid, task.GraphDOT:
		return lang, nil
	default:
		return "", usagef("no graph language is called %q; --language is %q or %q",
			lang, task.GraphMermaid, task.GraphDOT)
	}
}

// newShowCmd prints one task, and writes nothing.
func newShowCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <id>",
		Short: "print one task: its state, its dependencies and its criteria",
		Long: `show prints what the log says about one task, and changes nothing.

It emits YAML, the shape a definition is written in, with the same key names
going out as coming in for every key that is settable.

The output does not round-trip. It carries what the log derived as well -- the
task's state, the state of each dependency and each conflict, and whether each
criterion has been answered -- and a definition read back refuses an unknown
key, so feeding this output in is an error rather than a silent half-update.
--spec emits the settable subset, which does round-trip, and is empty of
anything derived. A conflict is in the subset of both of its tasks, and the two
in one file state it once. A task on the board leaves out one with a removed
task, add taking no such conflict; a removed task's own subset states every one
it has, so that it loads as the task it was.

--output text prints the brief instead: the same facts laid out for a person,
with whatever either gate refuses as things stand and the name an override
records it under. It is the read-only twin of start, so an implementer
re-dispatched onto a task somebody already started is never locked out of its
brief.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := output(v)
			if err != nil {
				return err
			}
			spec := v.GetBool("spec")
			if spec && out != task.OutputYAML {
				return usagef("--spec emits the subset a definition is read back from, and %q is not"+
					" a shape anything reads back: drop one of the two", out)
			}
			_, d, err := opened(v)
			if err != nil {
				return err
			}
			id := args[0]
			switch {
			case spec:
				// A task the board does not hold has no settable subset, and
				// emitting its id alone would be an add input somebody could feed
				// back -- which would create the task rather than report it. The
				// derived rendering answers the same question honestly, with
				// `defined: false`, so the diagnosis names it.
				if !d.Board().Declares(id) {
					return rejectionf("the board holds no task %s, so there is no definition to emit:"+
						" show without --spec reports what the log does hold about that id", task.Shown(id))
				}
				return task.WriteSpec(cmd.OutOrStdout(), d.Board(), id)
			case out == task.OutputYAML:
				return task.Describe(cmd.OutOrStdout(), d.Board(), id)
			default:
				writeBrief(cmd.OutOrStdout(), d.Board(), id)
				return nil
			}
		},
	}
	addOutputFlag(cmd, task.OutputYAML)
	cmd.Flags().Bool("spec", false,
		"emit only the settable subset: the keys a definition is written with, and nothing derived")
	return cmd
}

// newHistoryCmd prints what happened, and writes nothing.
func newHistoryCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "history [<id>]",
		Short: "print what happened to a task, in log order, with the evidence",
		Long: `history prints the log's own account: who did what, why, and what it carried.

Every other reading of the log is folded. The board, the brief and show report
where a task stands, which is what a decision is made against, and the fold
keeps the latest answer per criterion: a criterion that failed on Monday and
passed on Wednesday reads as answered. This verb reports the events
themselves, so Monday is in it, and so are the actor and the reason of every
act -- which is what an event carries and a file's diff does not.

It is also where a result's data is read. show carries whether a criterion is
answered and the tree the answer named, and not the answer: data is unbounded
and the tool never interprets it, so the verb a person reads constantly does
not print it and this one, asked for it, does.

With no id, it reports every task's events in one list, each line naming the
task. With an id, that task's alone -- a conflict declared or dropped from its
other end included, that line naming the task it was typed on -- and an id the
log holds nothing about is an empty history rather than an error, as show
reports an unadded task rather than refusing.

Order is the log's own, oldest first, and there are no times in it: an event
carries no clock, so two copies of a board agree about order without agreeing
about a clock. Each entry carries the event's own id, which is the trailer of
the commit that appended it, so git log on the log branch is what dates it.

--output yaml emits the same account for a caller, with every result's data
whole.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := output(v)
			if err != nil {
				return err
			}
			l, err := openLog(v)
			if err != nil {
				return err
			}
			// Read and not the fold: the fold is the summary this verb exists
			// not to give.
			events, readErr := l.Read()
			if readErr != nil && len(events) == 0 {
				return readErr
			}
			// As status does, and for its reasons: one object this binary will
			// not read must not cost the account of everything that is whole,
			// the call still fails, and readErr is returned rather than printed
			// here so that main prints it once.
			var id string
			if len(args) == 1 {
				id = args[0]
			}
			write := task.RenderHistory
			if out == task.OutputYAML {
				write = task.WriteHistory
			}
			if err := write(cmd.OutOrStdout(), events, id); err != nil {
				return err
			}
			return readErr
		},
	}
	addOutputFlag(cmd, task.OutputText)
	return cmd
}

// addOutputFlag gives a verb that renders the one flag that chooses a
// rendering.
//
// The default is the verb's, because the two defaults differ and both are the
// design's: show emits YAML, since a task read back is read by something, and
// status renders for a person, since the flood bar is a picture rather than
// data. Declaring it here rather than defaulting inside the verb is what makes
// --help say which one it is.
func addOutputFlag(cmd *cobra.Command, def task.Output) {
	cmd.Flags().String("output", string(def),
		fmt.Sprintf("%s or %s (PITMASTER_OUTPUT)", task.OutputYAML, task.OutputText))
}

// output reads the rendering the caller asked for. A rendering this binary
// does not have is a usage error: Render refuses it too, and reaching that
// refusal would spend a log read on a typo.
//
// An empty value is refused along with the rest rather than falling back to the
// verb's default. The default is what the flag is declared with, so an empty
// one came from a caller who said --output= or set the environment variable to
// nothing, and answering that with a rendering it did not choose is the silent
// default this layer refuses everywhere else.
func output(v *viper.Viper) (task.Output, error) {
	switch out := task.Output(strings.TrimSpace(v.GetString("output"))); out {
	case task.OutputText, task.OutputYAML:
		return out, nil
	default:
		return "", usagef("no rendering is called %q; --output is %q or %q",
			out, task.OutputYAML, task.OutputText)
	}
}

// newPushCmd publishes the log.
func newPushCmd(v *viper.Viper) *cobra.Command {
	return &cobra.Command{
		Use:   "push",
		Short: "publish the log to the remote, and report what the remote holds",
		Long: `push publishes the log, fast-forward only, and reads the remote back.

A lost response is three states and not a failure, so the push is confirmed
rather than assumed: a remote holding the local tip is the receipt in all
three, which is what makes running this again safe. A remote that cannot be
fast-forwarded is the one real failure.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, err := openLog(v)
			if err != nil {
				return err
			}
			if pushErr := l.Push(); pushErr != nil {
				return pushErr
			}
			local, remote, err := l.PushStatus()
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s\n  local   %s\n  remote  %s\n",
				task.BranchRef(v.GetString("branch")), local, remote)
			return nil
		},
	}
}

// newPullCmd takes the published log into this copy.
func newPullCmd(v *viper.Viper) *cobra.Command {
	return &cobra.Command{
		Use:   "pull",
		Short: "take the published log into this copy, fast-forward only",
		Long: `pull brings the board somebody else published into this copy.

It is push on the other side. A clone's plain fetch leaves the log as a remote
ref that no verb reads, so a fresh clone reports no board at all until this
runs; after it, every verb reads what the remote published.

It is fast-forward only. The log is a line of commits each appending one
event, so a copy that holds appends the remote does not is not behind it but
divergent, and taking the remote's over them would drop events this copy
holds. A divergence moves nothing and says so; a remote with nothing new is
not an error and writes nothing.

It does not merge, and there is no verb that does. Two copies that both
appended are two writers, which is the state this design keeps a
compare-and-swap at the tip to prevent: read the log and make the act again
against what it now says.

A board on --branch other-board is taken by this same command, which is the
reason it exists rather than a line of git in the guide: the refspec follows
the branch the verbs were already told about.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			branch := v.GetString("branch")
			ref := task.BranchRef(branch)
			before, after, err := task.PullLog(v.GetString("repo"), ref)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			switch before {
			case "":
				fmt.Fprintf(out, "took %s from the remote, at %s\n", branch, after)
			case after:
				fmt.Fprintf(out, "%s is already what the remote holds, at %s\n", branch, after)
			default:
				fmt.Fprintf(out, "%s moved from %s to %s\n", branch, before, after)
			}
			return nil
		},
	}
}

// addForceFlag gives a gated verb the escape hatch, so that one wording serves
// every verb that has one.
//
// The reason is the flag's VALUE. A force always carries one that way, where a
// --force beside a --reason would have let somebody write the first and forget
// the second, and the verb would then have had to refuse a flag for missing
// another flag.
func addForceFlag(cmd *cobra.Command) {
	cmd.Flags().String("force", "",
		"waive what this verb refuses, recording each refusal by name and this as the reason; nothing waives unadded, accepted or removed")
}

// forced reads the override the call carries.
//
// It is read off the command and NOT through viper, which is the second place
// this layer goes around it and the only one whose reason is not about parsing.
// Every other value a verb reads may come from the environment or a config
// file; an override may not. PITMASTER_FORCE exported in a shell would waive
// every gate in front of every later command, with nothing on any command line
// saying so -- which is the hatch becoming the route, the one failure the whole
// mechanism is built against. An override is a decision made per act, so it is
// spelled on the act.
//
// An empty value given on purpose is refused rather than read as no override. A
// force records why, and `--force ""` says the caller meant to override and
// wrote no reason; taking that as "no --force at all" would answer a call
// nobody meant with the gate's own refusal and say nothing about the flag.
func forced(cmd *cobra.Command) (task.Force, error) {
	reason, err := cmd.Flags().GetString("force")
	if err != nil {
		return "", fmt.Errorf("reading --force: %w", err)
	}
	if strings.TrimSpace(reason) == "" && cmd.Flags().Changed("force") {
		return "", usagef("--force records why the gate was overridden, and no reason was given")
	}
	return task.Force(reason), nil
}

// override is what a forced act reports: every refusal it waived, by name, and
// the reason it recorded.
//
// It is printed before the act's own line, as the overrides are appended before
// the act's own event, so what a reader sees in order is what the log holds in
// order.
//
// The names print as they stand: each was built from a refusal this call's own
// gate raised, whose every part is an id, an actor or a criterion's name the
// decoder refuses unless it is printable (task/event.go, Event.validate). The
// reason is free text nobody has checked, so it goes through Safe
// (task/status.go, THE RULE).
func override(w io.Writer, b task.Board, id string, waived []string, force task.Force) {
	if len(waived) == 0 {
		return
	}
	fmt.Fprintf(w, "recorded %s on %s (%s): %s\n",
		count(len(waived), "override", "overrides"), defined(b, id),
		strings.Join(waived, ", "), task.Safe(strings.TrimSpace(string(force))))
}
