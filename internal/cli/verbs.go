package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// newInitCmd creates the event log branch.
//
// It is the one verb that creates it, and it creates nothing else: no task,
// no adoption boundary, no file in the tracked repository. A new repository's
// first five minutes are `pitmaster init`, then the tasks (owner,
// 2026-12-14).
//
// The alternative considered was the first write creating the branch when
// none exists, which is what the code did. It was rejected: a board comes
// into existence once and deliberately, and a write that creates what it
// cannot find turns a mistyped --branch into a second empty board nobody
// asked for.
//
// It is idempotent. A log that already exists is reported as it stands and
// nothing is written, so running it twice is not a mistake somebody has to
// undo. Two inits racing is settled in the log layer, whose update-ref
// compares against an empty old value, so one of them creates the branch and
// the other is told the ref already exists (task.InitLog).
func newInitCmd(v *viper.Viper) *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "create the event log branch this repository's task state lives on",
		Long: `init creates the branch the event log lives on, and nothing else.

Every other verb opens that branch and none of them creates it: an absent log
and an empty one are different facts, and a verb that created the log it could
not find would turn the first into the second.

It writes no task and no file in the tracked repository. What a task waits for
and what finishing it means come from the repository's own plan files, read
from a ref; this makes the place the answers about them are recorded.

Running it on a repository that already has a log reports the log and writes
nothing.`,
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

// newAddCmd records a task on the board.
//
// The verb is `add` and the event is `Registered`. "Register" described the
// implementation and "add" is what the person is doing, so the command moved
// and the log did not: the log is append-only and content-addressed, and
// renaming what an event spells would change every id in it (owner,
// 2026-12-14).
func newAddCmd(v *viper.Viper) *cobra.Command {
	return &cobra.Command{
		Use:   "add <id> <title>",
		Short: "put a task on the board, with nothing but its id and its title",
		Long: `add takes an id and a title and nothing else, and writes no file.

Capture costs one command and never a pull request: what the task waits for
and what finishing it means are a later, reviewed change to the tracked
repository's own plan files, and until that lands the task is a draft the
board shows rather than something nobody wrote down.

The title is recorded on the event. An event carries no title field of its own
(event.go, Event), so it rides in the event's reason, where it is provenance
for a reader of the log; the title the board renders is the definition's.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			who, err := actor(v)
			if err != nil {
				return err
			}
			id, title := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
			if id == "" {
				return usagef("a task goes on the board under an id, and none was given")
			}
			if title == "" {
				return usagef("a task goes on the board with a title, and none was given")
			}
			l, err := openLog(v)
			if err != nil {
				return err
			}
			e := task.Event{Task: id, Kind: task.Registered, Actor: who, Reason: title}
			if err := l.AppendAt(l.Tip(), e); err != nil {
				return fmt.Errorf("adding %s: %w", id, err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "added %s: %s\n", id, title)
			return nil
		},
	}
}

// newClaimCmd starts a task and hands back its brief.
func newClaimCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "claim <id>",
		Short: "start a task, and print the brief the claim earns",
		Long: `claim records that this actor has started a task.

The gate refuses a task nobody registered, one whose declaration pitmaster
could not read in full, one nobody has written criteria for, one whose
prerequisites have not reached the release they name, and one somebody else
holds. Every refusal it raised is printed with the name a force would have to
quote.

A claim that lands prints the task's brief, which is what show prints: a
re-dispatched implementer is never locked out of a brief by the claim it
already made.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			f, err := forceFlags(v)
			if err != nil {
				return err
			}
			s, err := load(v)
			if err != nil {
				return err
			}
			l, err := openLog(v)
			if err != nil {
				return err
			}
			d, err := decide(l, s, task.OpClaim, id, who, f)
			if err != nil {
				return err
			}
			if claimErr := task.Claim(l, d, s.graph, s.defs, id, who); claimErr != nil {
				return claimErr
			}
			after, err := task.FoldLog(l)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "claimed %s\n\n", id)
			writeBrief(out, s, after.States(), id)
			return nil
		},
	}
	addForceFlags(cmd, "claim")
	return cmd
}

// newUnclaimCmd gives a claim up.
//
// The verb is unclaim and not release because Release is already a type in
// this program -- the release condition a blocker holds -- and two meanings
// for one word in the one vocabulary a reader learns is a bug waiting to be
// filed (owner, 2026-12-11).
func newUnclaimCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "unclaim <id>",
		Short: "give up a claim, putting the task back in the queue",
		Long: `unclaim frees a claim, so a dead agent is not a reason to force.

It withdraws the claim and nothing else: an accepted task has no claim to give
up, and withdrawing an acceptance is the retract verb.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			why, err := required(v, "reason",
				"giving up a claim records why the task is going back in the queue")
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
			if err := task.Unclaim(l, d, id, who, why); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s is back in the queue: %s\n", id, why)
			return nil
		},
	}
	cmd.Flags().String("reason", "", "why the task is going back in the queue (PITMASTER_REASON)")
	return cmd
}

// newCloseCmd accepts a task against its criteria.
func newCloseCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "close <id>",
		Short: "accept a task against its criteria, recording the evidence",
		Long: `close records a task accepted, with one result per criterion that binds.

The results are recorded and not produced: pitmaster does not run the
commands, because a multi-minute build queues behind one host-wide lock and
would run against a tree another change may have broken. A close supplies the
result of a run that already happened.

--evidence reads a JSON array of results in the shape the event log stores
them: {"criterion": 0, "command": [...], "exit_code": 0, "tail": "...",
"tree": "<the tree the command ran against>"}. - reads standard input.
--attest <n>=<text> is the short form for a criterion no command settles.

The criteria that bind are the definition's. --criteria names the list this
close read, where it was a different one; the difference is recorded on the
event and never adjudicated, because no program can tell a criterion that was
reworded from one that was weakened.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			f, err := forceFlags(v)
			if err != nil {
				return err
			}
			c, err := closing(v, who, cmd.InOrStdin())
			if err != nil {
				return err
			}
			s, err := load(v)
			if err != nil {
				return err
			}
			l, err := openLog(v)
			if err != nil {
				return err
			}
			d, err := decide(l, s, task.OpClose, id, who, f)
			if err != nil {
				return err
			}
			if err := task.Close(l, d, s.graph, s.defs, id, c); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "accepted %s against %d results\n", id, len(c.Results))
			return nil
		},
	}
	flags := cmd.Flags()
	flags.String("controller", "", "the one other actor the gate accepts as a closer (PITMASTER_CONTROLLER)")
	flags.String("evidence", "", "a JSON array of results, or - for standard input")
	flags.StringArray("attest", nil, "<criterion>=<what was attested>, repeatable")
	flags.String("criteria", "", "a YAML list of the criteria this close read, where it read another, or - for standard input")
	addForceFlags(cmd, "close")
	return cmd
}

// closing reads what the close says about itself out of the flags.
func closing(v *viper.Viper, who string, stdin io.Reader) (task.Closing, error) {
	results, err := evidence(v, stdin)
	if err != nil {
		return task.Closing{}, err
	}
	criteria, err := closingCriteria(v, stdin)
	if err != nil {
		return task.Closing{}, err
	}
	return task.Closing{
		Closer:     who,
		Controller: strings.TrimSpace(v.GetString("controller")),
		Criteria:   criteria,
		Results:    results,
	}, nil
}

// evidence is the results the close records: the JSON file or standard input
// --evidence names, then every --attest in the order it was given.
func evidence(v *viper.Viper, stdin io.Reader) ([]task.Result, error) {
	var results []task.Result
	if src := strings.TrimSpace(v.GetString("evidence")); src != "" {
		data, err := readSource(src, stdin)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &results); err != nil {
			return nil, usagef("the evidence in %s is not a JSON array of results: %w", src, err)
		}
	}
	for _, spec := range v.GetStringSlice("attest") {
		position, text, found := strings.Cut(spec, "=")
		if !found {
			return nil, usagef("--attest reads <criterion>=<what was attested>, and %q names no criterion", spec)
		}
		i, err := strconv.Atoi(strings.TrimSpace(position))
		if err != nil {
			return nil, usagef("--attest %q: %q is not a criterion's position: %w", spec, position, err)
		}
		results = append(results, task.Result{Criterion: i, Attested: strings.TrimSpace(text)})
	}
	return results, nil
}

// closingCriteria reads the list the closer says it read, where it named one.
// An empty list is the absence of a second list to compare and not a finding
// that the two agree (gate.go, CriteriaDrift).
func closingCriteria(v *viper.Viper, stdin io.Reader) ([]task.Criterion, error) {
	src := strings.TrimSpace(v.GetString("criteria"))
	if src == "" {
		return nil, nil
	}
	data, err := readSource(src, stdin)
	if err != nil {
		return nil, err
	}
	var criteria []task.Criterion
	if err := yaml.Unmarshal(data, &criteria); err != nil {
		return nil, usagef("the criteria in %s do not parse as a YAML list: %w", src, err)
	}
	return criteria, nil
}

// readSource reads a file the caller named, or standard input for -.
func readSource(src string, stdin io.Reader) ([]byte, error) {
	if src == "-" {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return nil, fmt.Errorf("reading standard input: %w", err)
		}
		return data, nil
	}
	//nolint:gosec // the path is an argument of this command line, which is the one place a path is allowed to come from
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", src, err)
	}
	return data, nil
}

// newRetractCmd withdraws an acceptance.
func newRetractCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "retract <id>",
		Short: "withdraw an acceptance, without cascading",
		Long: `retract withdraws a judgment that no longer stands.

It does not cascade. A dependent whose own work had already started is
reported and left exactly as it is: whether that work has to be redone is a
judgment for a person, and a program that un-accepted a chain of tasks would
be taking it.`,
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
			r, err := task.Retract(l, d, s.graph, id, who, why)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "withdrew the judgment on %s: %s\n", r.Task, why)
			if len(r.Dependents) == 0 {
				return nil
			}
			fmt.Fprintf(out, "these had already started on it, and nothing was done to them:\n")
			for _, dep := range r.Dependents {
				fmt.Fprintf(out, "  %s  %s  %s\n", dep.Task, statusName(dep.Status), dep.Claimant)
			}
			return nil
		},
	}
	cmd.Flags().String("reason", "", "why the judgment no longer stands (PITMASTER_REASON)")
	return cmd
}

// newForceCmd records an override of one refusal.
func newForceCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "force <claim|close> <id>",
		Short: "record an override of one refusal a gate raised",
		Long: `force records that one refusal was overridden, and does not act on it.

The claim or close that follows is an ordinary one, which finds the refusal
covered; keeping the two apart is what makes the exception a line in the log
rather than a flag on a command. claim --force and close --force do both in
one call.

The refusal named must be one the gate raised in this call. show prints each
refusal with the name to quote. An override lapses on its own once the gate
stops raising the refusal it names, which is what keeps the hatch from
becoming the route.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			op, err := gateOp(args[0])
			if err != nil {
				return err
			}
			id := args[1]
			who, err := actor(v)
			if err != nil {
				return err
			}
			f, err := forceArgs(v)
			if err != nil {
				return err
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
			if err := task.Force(l, d, s.graph, s.defs, op, id, who, f.reason, f.overrides); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "recorded the override of %s on %s: %s\n", f.overrides, id, f.reason)
			return nil
		},
	}
	flags := cmd.Flags()
	flags.String("reason", "", "why the gate was overridden (PITMASTER_REASON)")
	flags.String("overrides", "", "the refusal this overrides, as show prints it (PITMASTER_OVERRIDES)")
	return cmd
}

// gateOp reads the gate a force names. A gate this binary does not have is a
// usage error and not a refusal: naming one is a command nobody could have
// meant, and the gate layer says so itself (gate.go, gateRefusals).
func gateOp(name string) (task.GateOp, error) {
	switch op := task.GateOp(name); op {
	case task.OpClaim, task.OpClose:
		return op, nil
	default:
		return "", usagef("a force names the gate it overrides, and %q is not one: it is %q or %q",
			name, task.OpClaim, task.OpClose)
	}
}

// newStatusCmd renders the board.
func newStatusCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "render the board: the flood bar, every unit, every task",
		Long: `status renders what the log says, and exits non-zero where it cannot read it.

A missing log is not an empty board. An absent log and an empty log are
different facts, and a clean board printed for the first is the most
convincing lie this tool could tell, so a log the repository does not hold is
an error and nothing is printed.

--unit names the units to render, in the order to render them, and is the only
place that list comes from: a unit whose plan file holds no definitions yet has
no definition to derive it from, and deriving the list would quietly lose it.
A unit a definition names and --unit does not is rendered after the named ones.

--audit adds every acceptance that rested on something no command answered and
every override that still stands. It reads the events, so the view reports how
many it read: "nothing to report" and "nothing was read" look alike without it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			format, err := boardFormat(v)
			if err != nil {
				return err
			}
			s, err := load(v)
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
			if readErr != nil {
				// The log holds something this binary will not read, and the
				// rest of it is whole. One hand-edited object must not cost
				// the whole board, so the board is rendered -- and the call
				// still fails, so that nothing automated takes a board read
				// around a refusal for a board read whole.
				fmt.Fprintln(cmd.ErrOrStderr(), readErr)
			}
			reportFindings(cmd.ErrOrStderr(), s.findings, v.GetBool("findings"))
			opts := task.RenderOpts{
				Format: format,
				Audit:  v.GetBool("audit"),
				Units:  v.GetStringSlice("unit"),
				Graph:  s.graph,
				// The events, not only the states they fold to: whether an
				// acceptance recorded a result a command produced is a fact
				// about the evidence on the events, which no State carries
				// and the folded snapshot does not expose (status.go,
				// RenderOpts.Events).
				Events: events,
			}
			if err := task.Render(cmd.OutOrStdout(), s.defs, task.Fold(events), opts); err != nil {
				return err
			}
			return readErr
		},
	}
	flags := cmd.Flags()
	flags.String("format", string(task.FormatHuman), "human or json (PITMASTER_FORMAT)")
	flags.Bool("audit", false, "add the audit view (PITMASTER_AUDIT)")
	flags.StringArray("unit", nil, "a unit to render, repeatable, in the order given")
	flags.Bool("findings", false, "list what the load could not decide, rather than counting it")
	return cmd
}

// boardFormat reads the rendering the caller asked for. A rendering this
// binary does not have is a usage error: Render refuses it too, and reaching
// that refusal would spend a load and a log read on a typo.
func boardFormat(v *viper.Viper) (task.Format, error) {
	switch format := task.Format(v.GetString("format")); format {
	case task.FormatHuman, task.FormatJSON:
		return format, nil
	default:
		return "", usagef("no rendering is called %q; it is %q or %q",
			format, task.FormatHuman, task.FormatJSON)
	}
}

// newShowCmd prints one task's brief, and writes nothing.
func newShowCmd(v *viper.Viper) *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "print one task's criteria, blockers and plan heading",
		Long: `show prints a task's brief and changes nothing.

It is the read-only twin of claim, and it exists so that an implementer
re-dispatched onto a task somebody already claimed is never locked out of the
brief: the claim is how the brief is earned, and the brief is plan text
anybody can read.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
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
			writeBrief(cmd.OutOrStdout(), s, d.States(), args[0])
			return nil
		},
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

// forcing is the override a verb was asked to record before it acts.
type forcing struct {
	on        bool
	reason    string
	overrides string
}

// addForceFlags gives a gated verb the three flags that force it.
func addForceFlags(cmd *cobra.Command, gate string) {
	flags := cmd.Flags()
	flags.Bool("force", false, "record an override of one refusal, then "+gate+" over it")
	flags.String("reason", "", "with --force: why the gate was overridden (PITMASTER_REASON)")
	flags.String("overrides", "", "with --force: the refusal to override, as show prints it (PITMASTER_OVERRIDES)")
}

// forceFlags reads --force and the two flags a force cannot be recorded
// without.
//
// Both are required at this layer as well as in the gate, which is where the
// requirement belongs twice over: the gate answers a force with no reason
// with a plain error rather than a refusal, and this layer is what turns that
// into the usage code rather than spending a load and a log read first.
//
// A reason or a refusal given with no --force is refused too. Reading a flag
// the call cannot act on, and acting anyway, is how a caller learns that
// pitmaster ignored half of what it said.
func forceFlags(v *viper.Viper) (forcing, error) {
	if !v.GetBool("force") {
		if strings.TrimSpace(v.GetString("reason")) != "" || strings.TrimSpace(v.GetString("overrides")) != "" {
			return forcing{}, usagef("--reason and --overrides describe a force, and --force was not given")
		}
		return forcing{}, nil
	}
	f, err := forceArgs(v)
	if err != nil {
		return forcing{}, err
	}
	f.on = true
	return f, nil
}

// forceArgs reads the reason and the refusal a force names, for the force
// verb, where there is no flag to ask about.
func forceArgs(v *viper.Viper) (forcing, error) {
	reason, err := required(v, "reason", "a force records why the gate was overridden")
	if err != nil {
		return forcing{}, err
	}
	overrides, err := required(v, "overrides",
		"a force names the refusal it overrides, as show prints it")
	if err != nil {
		return forcing{}, err
	}
	return forcing{reason: reason, overrides: overrides}, nil
}

// decide is the state a gate decides against: the fold of the log, with an
// override recorded first where the call asked for one.
//
// The fold is taken again after a force because the override is an event of
// its own and the gate that follows is an ordinary one which finds the
// refusal covered. A decision folded before the override would not see it
// (gate.go, Force).
func decide(l *task.Log, s session, op task.GateOp, id, who string, f forcing) (task.Folded, error) {
	d, err := task.FoldLog(l)
	if err != nil || !f.on {
		return d, err
	}
	if err := task.Force(l, d, s.graph, s.defs, op, id, who, f.reason, f.overrides); err != nil {
		return task.Folded{}, err
	}
	return task.FoldLog(l)
}
