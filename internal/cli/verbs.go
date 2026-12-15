package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"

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

// newStartCmd starts a task and hands back its brief.
func newStartCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "start <id>",
		Short: "start a task, and print its brief",
		Long: `start records that this actor has taken up a task.

The gate refuses a task the board does not hold, one nobody has written
criteria for, one whose dependencies are not done, and one somebody else is
already working on. Every refusal it raised is printed with the name a force
would have to quote.

A start that lands prints the task's brief, which is what show prints: a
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
			l, err := openLog(v)
			if err != nil {
				return err
			}
			d, err := decide(l, task.OpStart, id, who, f)
			if err != nil {
				return err
			}
			if startErr := task.Start(l, d, id, who); startErr != nil {
				return startErr
			}
			after, err := task.FoldLog(l)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "started %s\n\n", id)
			writeBrief(out, after.Board(), id)
			return nil
		},
	}
	addForceFlags(cmd, "start")
	return cmd
}

// newStopCmd gives a claim up.
func newStopCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stop <id>",
		Short: "give up a claim, putting the task back in the queue",
		Long: `stop frees a claim, so a dead agent is not a reason to force.

It withdraws the claim and nothing else: work that had already merged stays
merged and unaccepted, and withdrawing an acceptance is the retract verb.`,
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
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			if err := task.Stop(l, d, id, who, why); err != nil {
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
		Long: `close records a task accepted, with an answer to every criterion it carries.

The results are recorded and not produced: pitmaster does not run the
commands, because a multi-minute build queues behind one host-wide lock and
would run against a tree another change may have broken. A close supplies the
result of a run that already happened.

--evidence reads a YAML or JSON list of results, each naming the criterion it
answers, optionally the tree it ran against, and a data map pitmaster stores
and never reads:

  - criterion: gc-column
    tree: 9a1f7b5
    data:
      exit: 0
      tail: |
        ok  ./hack/olhsched  4.1s

- reads standard input. --attest <name>=<text> is the short form for a
criterion no command settles.

Nothing here judges an answer. exit: 0 is as acceptable to the gate as exit:
1, and what checks the answers is a person reading them before closing.`,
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
			results, err := evidence(v, cmd.InOrStdin())
			if err != nil {
				return err
			}
			l, err := openLog(v)
			if err != nil {
				return err
			}
			d, err := decide(l, task.OpClose, id, who, f)
			if err != nil {
				return err
			}
			if err := task.Close(l, d, id, who, strings.TrimSpace(v.GetString("note")), results); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "accepted %s, recording %d results\n", id, len(results))
			return nil
		},
	}
	flags := cmd.Flags()
	flags.String("evidence", "", "a YAML or JSON list of results, or - for standard input")
	flags.StringArray("attest", nil, "<criterion>=<what was attested>, repeatable")
	flags.String("note", "", "what the acceptance records about itself")
	addForceFlags(cmd, "close")
	return cmd
}

// attestKey is the key an --attest result files its text under. The map is
// never interpreted, so this is a convention for a reader rather than a field
// (event.go, Result.Data).
const attestKey = "attest"

// evidence is the results the close records: the file or standard input
// --evidence names, then every --attest in the order it was given.
func evidence(v *viper.Viper, stdin io.Reader) ([]task.Result, error) {
	var results []task.Result
	if src := strings.TrimSpace(v.GetString("evidence")); src != "" {
		data, err := readSource(src, stdin)
		if err != nil {
			return nil, err
		}
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		dec.KnownFields(true)
		if err := dec.Decode(&results); err != nil {
			// The decoder's error quotes the bytes the file chose, so it is
			// neutralized rather than wrapped: specfile.go, unreadable.
			return nil, usagef("the evidence in %s is not a list of results: %s", src, unreadable(err))
		}
	}
	for _, spec := range v.GetStringSlice("attest") {
		name, text, found := strings.Cut(spec, "=")
		name = strings.TrimSpace(name)
		switch {
		case !found:
			return nil, usagef("--attest reads <criterion>=<what was attested>, and %q names no criterion", spec)
		case name == "":
			return nil, usagef("--attest %q names no criterion", spec)
		case strings.TrimSpace(text) == "":
			return nil, usagef("--attest %q attests nothing, and a result may not say nothing", spec)
		}
		results = append(results, task.Result{
			Criterion: name,
			Data:      map[string]any{attestKey: strings.TrimSpace(text)},
		})
	}
	return results, nil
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
		Use:   "force <start|close> <id>",
		Short: "record an override of one refusal a gate raised",
		Long: `force records that one refusal was overridden, and does not act on it.

The start or close that follows is an ordinary one, which finds the refusal
covered; keeping the two apart is what makes the exception a line in the log
rather than a flag on a command. start --force and close --force do both in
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
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			if err := task.Force(l, d, op, id, who, f.reason, f.overrides); err != nil {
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
func gateOp(name string) (task.Op, error) {
	switch op := task.Op(name); op {
	case task.OpStart, task.OpClose:
		return op, nil
	default:
		return "", usagef("a force names the gate it overrides, and %q is not one: it is %q or %q",
			name, task.OpStart, task.OpClose)
	}
}

// newStatusCmd renders the board.
func newStatusCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "render the board: the flood bar, every group, every task",
		Long: `status renders what the log says, and exits non-zero where it cannot read it.

A missing log is not an empty board. An absent log and an empty log are
different facts, and a clean board printed for the first is the most
convincing lie this tool could tell, so a log the repository does not hold is
an error and nothing is printed.

It renders for a person by default. The flood bar is a picture, not data, so
--output yaml is what a caller reads: every task the log holds, flat and in id
order, with its own tags, the state the log says it is in and the counts.

--group-by names the tag the rows are grouped by, and is "unit" by default: a
unit is a tag like any other, so the board groups by any of them.

--group names the groups to render, in the order to render them, and is the
only place that list comes from: a group nothing carries the tag for yet has no
task to derive it from, and deriving the list would quietly lose it. A group a
task names and --group does not is rendered after the named ones.

Both of those shape the picture, so neither goes with --output yaml: the YAML
carries every task's tags and a caller groups them whichever way it needs.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts, err := boardOpts(v)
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
				// rest of it is whole. One hand-edited object must not cost the
				// whole board, so the board is rendered -- and the call still
				// fails, so that nothing automated takes a board read around a
				// refusal for a board read whole.
				fmt.Fprintln(cmd.ErrOrStderr(), readErr)
			}
			if err := task.Render(cmd.OutOrStdout(), task.Fold(events), opts); err != nil {
				return err
			}
			return readErr
		},
	}
	flags := cmd.Flags()
	addOutputFlag(cmd, task.OutputText)
	flags.String("group-by", task.DefaultGroup, "the tag key the board is grouped by (PITMASTER_GROUP_BY)")
	flags.StringArray("group", nil, "a group to render, repeatable, in the order given")
	return cmd
}

// boardOpts is the rendering status was asked for, and the grouping the
// picture takes.
//
// A grouping asked for alongside the rendering that is not grouped is refused
// here. Reading a flag the call cannot act on, and acting anyway, is how a
// caller learns that pitmaster ignored half of what it said -- the same answer
// --reason and --overrides get without --force. The default grouping is not a
// request, so `--output yaml` on its own is fine; naming another tag, or any
// group, is an instruction the YAML cannot carry out.
func boardOpts(v *viper.Viper) (task.RenderOpts, error) {
	out, err := output(v)
	if err != nil {
		return task.RenderOpts{}, err
	}
	opts := task.RenderOpts{
		Output: out,
		Group:  strings.TrimSpace(v.GetString("group-by")),
		Groups: v.GetStringSlice("group"),
	}
	if out == task.OutputYAML && (opts.Group != task.DefaultGroup || len(opts.Groups) > 0) {
		return task.RenderOpts{}, usagef(
			"--group-by and --group shape the board a person reads, and %q is not grouped:"+
				" every task in it carries its own tags, so a caller groups them whichever way it needs",
			task.OutputYAML)
	}
	return opts, nil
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
task's state, each dependency's state, and whether each criterion has been
answered -- and a definition read back refuses an unknown key, so feeding this
output in is an error rather than a silent half-update. --spec emits the
settable subset, which does round-trip, and is empty of anything derived.

--output text prints the brief instead: the same facts laid out for a person,
with whatever either gate refuses as things stand and the name a force would
have to quote. It is the read-only twin of start, so an implementer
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
					return usagef("the board holds no task %s, so there is no definition to emit:"+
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
// requirement belongs twice over: the gate answers a force with no reason with
// a plain error rather than a refusal, and this layer is what turns that into
// the usage code rather than spending a log read first.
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

// decide is the board a gate decides against: the fold of the log, with an
// override recorded first where the call asked for one.
//
// The fold is taken again after a force because the override is an event of
// its own and the gate that follows is an ordinary one which finds the refusal
// covered. A decision folded before the override would not see it (gate.go,
// Force).
func decide(l *task.Log, op task.Op, id, who string, f forcing) (task.Folded, error) {
	d, err := task.FoldLog(l)
	if err != nil || !f.on {
		return d, err
	}
	if err := task.Force(l, d, op, id, who, f.reason, f.overrides); err != nil {
		return task.Folded{}, err
	}
	return task.FoldLog(l)
}
