package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/jhoblitt/pitmaster/internal/forge"
	"github.com/jhoblitt/pitmaster/internal/task"
)

// openLog opens the log, for every verb but init.
//
// A log the repository does not hold is an error here, never an empty one. An
// absent log and an empty log are different facts, and the log layer returns a
// distinct error for the first rather than an empty slice for exactly this
// reason (log.go, ErrRefMissing).
//
// The writing verbs open it too, and do not create it. A board comes into
// existence once, deliberately, by a verb whose whole job that is: a write
// that created the branch it could not find would make `pitmaster add` on a
// mistyped --branch succeed by inventing a second, empty board beside the real
// one, and nothing would say so (owner, 2026-12-14: init is the verb, not
// add-creates-on-first-use).
//
// The absence names the verb that answers it. A diagnosis that does not say
// what to run is a dead end with better wording. Which verb that is turns on
// whether this copy has heard origin publish the board: a clone that has holds
// it as a remote ref no verb reads, and pull is what takes it.
func openLog(v *viper.Viper) (*task.Log, error) {
	branch := v.GetString("branch")
	l, err := task.OpenLog(v.GetString("repo"), task.BranchRef(branch))
	if !errors.Is(err, task.ErrRefMissing) {
		return l, err
	}
	heard, heardErr := task.LastHeard(v.GetString("repo"), task.BranchRef(branch))
	switch {
	case heardErr != nil:
		return nil, heardErr
	case heard != "":
		return nil, fmt.Errorf("%w, and origin publishes it, as this copy last heard: pitmaster pull takes it", err)
	default:
		return nil, fmt.Errorf("%w: pitmaster init creates it", err)
	}
}

// opened is the log and the board it folds to, which is what every verb but
// init and push reads first.
//
// One read of one log answers both halves of every question: what a task is
// and where it stands. Definitions used to be read from the tracked
// repository's plan files at a ref, which meant two reads that could describe
// two different worlds, and rules a gate checked against that could be edited
// outside the gate.
func opened(v *viper.Viper) (*task.Log, task.Folded, error) {
	l, err := openLog(v)
	if err != nil {
		return nil, task.Folded{}, err
	}
	d, err := task.FoldLog(l)
	if err != nil {
		return nil, task.Folded{}, err
	}
	return l, d, nil
}

// actor is who the events this call writes record.
//
// A missing one is a usage error and not a refusal: an event with no actor
// records a transition nobody is attributable for, which is the whole of what
// the field is for, and the gate that refuses one calls it the caller's
// mistake rather than the board's answer (gate.go, named).
func actor(v *viper.Viper) (string, error) {
	return required(v, "actor", "every event records who acted")
}

// required reads a flag a verb cannot act without. The check is here and not
// left to the gate so that a call nobody could have meant exits ExitUsage,
// whatever the gate would have called it.
func required(v *viper.Viper, name, why string) (string, error) {
	value := strings.TrimSpace(v.GetString(name))
	if value == "" {
		return "", usagef("--%s is required: %s", name, why)
	}
	return value, nil
}

// statusName names a status for a person, the zero one included: a task the
// log holds no definition for is unadded, and the fold keeps that name to
// itself (fold.go, statusUnadded).
func statusName(s task.Status) string {
	if s == "" {
		return "unadded"
	}
	return string(s)
}

// boundary is the window a verb that reads the forge works in.
//
// An absent one is refused rather than taken to mean "every merge there has
// ever been": a window with no start reads every pull request the repository
// has ever merged looking for trailers, and the ones from before this board
// existed cannot name a task it holds.
func boundary(v *viper.Viper) (string, error) {
	if since := strings.TrimSpace(v.GetString("since")); since != "" {
		return since, nil
	}
	return "", usagef("with no --since, every pull request the repository has ever merged is in scope: pass --since, the date this board's window starts at")
}

// lookup is the forge-backed PRLookup the verbs that ask the forge share.
//
// The ids on the board go in. A trailer naming an id that is not on it, a
// removed task's among them, is the one thing the lookup reports about a body
// (forge.MergedNamingUnknown).
//
// The concrete type comes back rather than the interface: the lookup answers
// one question task.PRLookup does not ask -- which merged pull requests had
// their bodies edited after they merged, so that no shipment is written from
// one -- and reportEdited is what makes that skip visible.
func lookup(ctx context.Context, v *viper.Viper, b task.Board, since string) (*forge.Lookup, error) {
	repos := v.GetStringSlice("forge")
	if len(repos) == 0 {
		return nil, usagef("--forge names a repository to ask about, as owner/repo, and may be given more than once: work lands in more than one, and numbers collide across them")
	}
	at, err := time.Parse(time.RFC3339, since)
	if err != nil {
		return nil, usagef("the window's start %q is not an RFC 3339 time: %w", since, err)
	}
	l, err := forge.New(forge.Options{
		Repos: repos,
		Since: at,
		Known: b.OnBoard(),
		Run:   forge.GH(ctx),
	})
	if err != nil {
		// Every refusal New makes is about what it was asked with.
		return nil, usageError{err: err}
	}
	return l, nil
}

// reportEdited names the merged pull requests whose bodies were edited after
// they merged.
//
// It is the signal beside the rule. task.Sync is what refuses the shipment one
// of these would mint, and it refuses one at a time: the first it meets ends
// the run. This says how many there are and which, so that whoever is about to
// fix them knows the size of what they are fixing.
func reportEdited(w io.Writer, prs *forge.Lookup) {
	edited, err := prs.EditedAfterMerge()
	if err != nil {
		// The fetch failed, which is already the caller's error to report.
		return
	}
	if len(edited) == 0 {
		return
	}
	fmt.Fprintf(w, "\n%d merged pull requests have bodies edited after they merged,"+
		" so what each body claims now is not evidence of what it claimed then,"+
		" and no shipment is written from one of them:\n", len(edited))
	for i := range edited {
		fmt.Fprintf(w, "  %s  merged %s, edited %s\n", edited[i],
			edited[i].MergedAt.UTC().Format(time.RFC3339), edited[i].Edited.At.UTC().Format(time.RFC3339))
	}
}

// addForgeFlags gives a verb that asks the forge the two flags it needs.
func addForgeFlags(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringArray("forge", nil, "a repository to ask the forge about, as owner/repo, repeatable")
	flags.String("since", "", "the start of the window of merges to read, RFC 3339 (PITMASTER_SINCE)")
}
