// Package cli builds the pitmaster command tree.
//
// Managed by go-conventions (references/cli.md owns the cobra and viper
// contract, references/logging.md the logger). Configuration precedence is
// flags, then PITMASTER_* environment variables, then the config file,
// then defaults, and every value is read back through viper -- with one
// measured exception, a flag given more than once, which define.go's repeated
// states the reason for.
//
// The verbs that write what a task IS are in define.go, and the YAML their -f
// reads in specfile.go; the gate verbs are in verbs.go, the three that read
// the forge in reconcile.go, and what every one of them loads first in
// session.go; exit.go owns the exit-code contract, which is the part of this
// layer a script depends on.
package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/jhoblitt/pitmaster/internal/task"
	"github.com/jhoblitt/pitmaster/internal/version"
)

// Run executes the command tree against args and returns the first error.
// The status to exit with is ExitCode's of what this returns.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	r := newRootCmd(stdin, stdout, stderr)
	r.cmd.SetArgs(args)
	reached, err := r.cmd.ExecuteContextC(ctx)
	if err != nil && !r.parsed {
		// cobra resolves the command and parses its flags before the root's
		// PersistentPreRunE runs, so an error with that still unreached came
		// from the resolution or the parse: an unknown verb, an unknown
		// flag, a value pflag would not take, a missing argument. Cobra
		// reports every one of those as a plain error, and this is the only
		// thing that tells them from a failure a verb reported itself.
		err = usageError{err: err}
	}
	// A call typed wrong is answered with how the command it reached is
	// called, whoever found the mistake: cobra, or a verb checking what cobra
	// cannot -- that add was given a title, that stop was given a reason.
	if typedWrong(err) {
		printUsage(reached)
	}
	return err
}

// printUsage writes how cmd is called to standard error, where a reader
// looking for output will not mistake it for any, and a blank line after it,
// because the error main prints next is otherwise the last line of a flag
// table.
//
// cmd.Usage would write to standard output: cobra sends usage to the output
// stream whenever one is set, and Run sets one.
func printUsage(cmd *cobra.Command) {
	fmt.Fprintln(cmd.ErrOrStderr(), cmd.UsageString())
}

// root is the command tree and the one thing Run has to know about its parse.
type root struct {
	cmd *cobra.Command

	// parsed is set by the root's PersistentPreRunE, which cobra runs after
	// it has resolved the command and parsed that command's flags. See Run.
	parsed bool
}

// newRootCmd builds the tree.
func newRootCmd(stdin io.Reader, stdout, stderr io.Writer) *root {
	r := &root{}
	v := viper.New()
	cmd := &cobra.Command{
		Use:   "pitmaster <verb>",
		Short: "track task state in a git-backed event log",
		Long: `pitmaster records what happened to a task, and derives the rest.

Status is never stored. Everything about a task -- its id, its title, its
tags, what it depends on and the acceptance criteria that say what finishing it
means -- is folded from an append-only event log on a branch of the repository
the tasks belong to, and is written only by these verbs. Nothing reads a
repository's documentation.

Exit codes are contract: 0 did it, 1 refused -- a gate, a reconciliation that
found the records and the repository disagreeing, a check that failed a pull
request -- 2 the call was malformed, 3 pitmaster could not carry it out.`,
		Version:       version.String(),
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			r.parsed = true
			return configure(cmd, v, stderr)
		},
		RunE: func(*cobra.Command, []string) error {
			// A tree of verbs called with no verb is not a question.
			return usagef("pitmaster does nothing on its own: name a verb")
		},
	}
	cmd.SetIn(stdin)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	pf := cmd.PersistentFlags()
	pf.String("config", "", "config file to read after flags and environment")
	pf.String("log-level", "info", "log level: debug, info, warn, or error (PITMASTER_LOG_LEVEL)")
	pf.String("log-format", "json", "log format: json or text (PITMASTER_LOG_FORMAT)")
	pf.String("repo", ".", "the repository whose tasks these are (PITMASTER_REPO)")
	pf.String("branch", task.DefaultBranch, "the branch the event log lives on (PITMASTER_BRANCH)")
	pf.String("actor", "", "who is acting, recorded on every event written (PITMASTER_ACTOR)")

	// The verbs are grouped because the split is real and already in their
	// argument shape: one group acts on a task and takes its id, the other
	// acts on the board or the record and takes none. A flat list of
	// thirteen made a reader find that out by reading all thirteen. One verb
	// takes the id optionally -- history, whose subject is one task's events
	// and whose no-argument form is that same list unfiltered -- and it is
	// in the task group, because the one task is what it is for.
	//
	// There is no force verb. An override is a waiver of what one act was
	// refused, so it is a flag on that act and not a verb of its own: one that
	// recorded the override and left somebody to run the act afterwards made
	// the exception two commands and made the override a standing grant with
	// nothing consuming it (verbs.go, addForceFlag).
	cmd.AddGroup(
		&cobra.Group{ID: groupTask, Title: "Working on a task:"},
		&cobra.Group{ID: groupBoard, Title: "The board and the record:"},
	)
	addGrouped(cmd, groupTask,
		newAddCmd(v),
		newStartCmd(v),
		newStopCmd(v),
		newRecordCmd(v),
		newCloseCmd(v),
		newRetractCmd(v),
		newRemoveCmd(v),
		newRestoreCmd(v),
		newShowCmd(v),
		newHistoryCmd(v),
		newDependCmd(v),
		newUndependCmd(v),
		newConflictCmd(v),
		newUnconflictCmd(v),
		newPrioritizeCmd(v),
		newCriteriaCmd(v),
		newTagCmd(v),
		newUntagCmd(v),
	)
	addGrouped(cmd, groupBoard,
		newInitCmd(v),
		newStatusCmd(v),
		newNextCmd(v),
		newGraphCmd(v),
		newPushCmd(v),
		newPullCmd(v),
		newSyncCmd(v),
		newCheckCmd(v),
		newReconcileCmd(v),
	)
	// cobra's own two go in the second group as well. Left ungrouped they
	// print under "Additional Commands", which reads as a third kind of verb
	// that this tool does not have.
	cmd.SetHelpCommandGroupID(groupBoard)
	cmd.SetCompletionCommandGroupID(groupBoard)

	r.cmd = cmd
	return r
}

// The verb groups the help renders under.
const (
	// groupTask is every verb that takes a task id and records a judgment
	// about that one task.
	groupTask = "task"

	// groupBoard is every verb that takes no task: what makes the board, what
	// reads it, and what compares it with the world.
	groupBoard = "board"
)

// addGrouped puts each verb in the tree under one group, so that no verb can
// be added without saying which group it belongs to -- an ungrouped one
// prints under a heading cobra invents.
func addGrouped(parent *cobra.Command, group string, verbs ...*cobra.Command) {
	for _, verb := range verbs {
		verb.GroupID = group
		parent.AddCommand(verb)
	}
}

// configure binds the command's flags and the environment into v, reads the
// config file when one is named, and installs the default logger. It runs
// before every command, so a subcommand's own flags are bound as well.
func configure(cmd *cobra.Command, v *viper.Viper, stderr io.Writer) error {
	v.SetEnvPrefix("PITMASTER")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_", ".", "_"))
	v.AutomaticEnv()
	if err := v.BindPFlags(cmd.Flags()); err != nil {
		return fmt.Errorf("binding flags: %w", err)
	}
	if cfg := v.GetString("config"); cfg != "" {
		v.SetConfigFile(cfg)
		if err := v.ReadInConfig(); err != nil {
			return fmt.Errorf("reading config %s: %w", cfg, err)
		}
	}
	return setupLogging(v, stderr)
}

func setupLogging(v *viper.Viper, w io.Writer) error {
	var level slog.Level
	if err := level.UnmarshalText([]byte(v.GetString("log-level"))); err != nil {
		return usagef("parsing log level: %w", err)
	}
	opts := &slog.HandlerOptions{Level: level}
	var handler slog.Handler
	switch format := v.GetString("log-format"); format {
	case "json":
		handler = slog.NewJSONHandler(w, opts)
	case "text":
		handler = slog.NewTextHandler(w, opts)
	default:
		return usagef("unknown log format %q; it is json or text", format)
	}
	slog.SetDefault(slog.New(handler))
	return nil
}
