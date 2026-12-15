package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/jhoblitt/pitmaster/internal/forge"
	"github.com/jhoblitt/pitmaster/internal/task"
)

// defaultRef is where definitions and the tracked repository's config are
// read from.
//
// It is a remote-tracking ref and not HEAD because a decision has to be taken
// against the branch the rest of the work is reasoned about: the worktrees
// four agents run in sit between 9 and 183 commits behind, and a graph read
// from a stale tree decides against prerequisites that have since been
// accepted (design, Task 3's "read from ref through git, never from the
// working tree").
const defaultRef = "origin/main"

// session is what every verb that asks about a task reads first: the
// definitions the tracked repository declares at a ref, the findings the load
// could not decide for itself, and the graph the two build.
//
// The findings travel with the definitions because a Finding is the only
// record that a task's blocker list is incomplete, and a graph built from
// definitions alone reports such a task startable (def.go, FindingKind).
type session struct {
	repo string
	ref  string

	// cfg is the tracked repository's own conventions, kept because one
	// reader needs them again: the heading scan a reconciliation compares the
	// definitions against reads the same plan globs with a wider idea of an
	// id (reconcile.go, PlanHeadings).
	cfg task.Config

	defs     map[string]task.Def
	findings []task.Finding
	graph    task.Graph
}

// load reads the tracked repository at --ref.
func load(v *viper.Viper) (session, error) {
	return loadAt(v, v.GetString("ref"))
}

// loadAt reads the tracked repository at one ref, which is --ref for every
// verb but the dependency-line lint: that one compares a pull request's head
// against its merge base, so it reads two.
func loadAt(v *viper.Viper, ref string) (session, error) {
	repo := v.GetString("repo")
	cfg, err := task.LoadConfig(repo, ref)
	if err != nil {
		return session{}, err
	}
	defs, findings, err := task.LoadDefs(repo, ref, cfg)
	if err != nil {
		return session{}, err
	}
	// The findings go in with the definitions, and a graph built without them
	// reports a task whose dependency line nobody could read as complete --
	// which also reads an override of that refusal as lapsed (graph.go,
	// BuildGraph; reconcile.go, Records.Graph).
	graph, findings, err := task.BuildGraph(defs, findings)
	if err != nil {
		return session{}, err
	}
	return session{repo: repo, ref: ref, cfg: cfg, defs: defs, findings: findings, graph: graph}, nil
}

// plans is the session as the dependency-line lint reads one: the definitions
// and the findings of the load AND the graph build, which is what a cycle
// closed by an added line is among (check.go, Load.Findings).
func (s session) plans() task.Load {
	return task.Load{Defs: s.defs, Findings: s.findings}
}

// ids are the task ids the board declares, in order.
func (s session) ids() []string { return slices.Sorted(maps.Keys(s.defs)) }

// about is every finding that names one task, which is what a brief reports:
// a task whose declaration nobody settled is held rather than startable, and
// the line somebody has to read is the only thing that unholds it.
func (s session) about(id string) []task.Finding {
	var out []task.Finding
	for _, f := range s.findings {
		if f.Task == id {
			out = append(out, f)
		}
	}
	return out
}

// reportFindings writes what the load could not decide to stderr, as a count
// by default and in full when the caller asked.
//
// A count rather than silence because a caller that reports status has to
// read the findings too (def.go, LoadDefs), and a count rather than the list
// because the first consumer carries 18 of them on day one and a board nobody
// can read is a board nobody reads.
func reportFindings(w io.Writer, findings []task.Finding, full bool) {
	if len(findings) == 0 {
		return
	}
	if !full {
		fmt.Fprintf(w, "%d findings the load could not decide; pass --findings to list them\n", len(findings))
		return
	}
	for _, f := range findings {
		fmt.Fprintln(w, f.String())
	}
}

// openLog opens the log, for every verb but init.
//
// A log the repository does not hold is an error here, never an empty one.
// An absent log and an empty log are different facts, and the log layer
// returns a distinct error for the first rather than an empty slice for
// exactly this reason (log.go, ErrRefMissing).
//
// The writing verbs open it too, and do not create it. A board comes into
// existence once, deliberately, by a verb whose whole job that is: a write
// that created the branch it could not find would make `pitmaster add` on a
// mistyped --branch succeed by inventing a second, empty board beside the
// real one, and nothing would say so (owner, 2026-12-14: init is the verb,
// not add-creates-on-first-use).
//
// The absence names the verb that answers it. A diagnosis that does not say
// what to run is a dead end with better wording.
func openLog(v *viper.Viper) (*task.Log, error) {
	branch := v.GetString("branch")
	l, err := task.OpenLog(v.GetString("repo"), task.BranchRef(branch))
	if errors.Is(err, task.ErrRefMissing) {
		return nil, fmt.Errorf("%w: pitmaster init creates it", err)
	}
	return l, err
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
// log holds no event for is unregistered, and the fold keeps that name to
// itself (fold.go, statusUnregistered).
func statusName(s task.Status) string {
	if s == "" {
		return "unregistered"
	}
	return string(s)
}

// adoptionBoundary is the boundary the log pins, where it holds one.
//
// It marks ONE thing and has only ever had one job: before it, the work was
// tracked by hand, so none of the board's ids existed and no body could name
// one. It is not the date a check went live and nothing dates that, because
// nothing is demanded of a body (task/reconcile.go's head).
//
// An Adoption event whose Reason is the boundary as an RFC 3339 time and
// nothing else -- the kind says what the time means -- is what pins it, and
// nothing in this binary writes one any more: the verb that did was the
// one-shot importer, which has run its only run. A log that holds one keeps
// it, and a log that does not takes --since. Nothing in the task package
// reads it: the boundary reaches task.Sync and the forge lookup as an
// argument, and this is where that argument comes from when the caller gives
// none, so that the boundary is reviewed once and not retyped per call.
func adoptionBoundary(events []task.Event) (string, bool) {
	for i := range events {
		if events[i].Kind != task.Adoption {
			continue
		}
		if at := strings.TrimSpace(events[i].Reason); at != "" {
			return at, true
		}
	}
	return "", false
}

// boundary is the adoption boundary a verb works to: --since where it was
// given, the log's where it pins one, and a usage error where there is
// neither.
//
// Neither is refused rather than taken to mean "every merge there has ever
// been". A window with no start reads all 717 of the first consumer's merged
// pull requests looking for trailers, and the 700-odd from before adoption
// cannot name a task the board holds because the board's ids did not exist
// when they merged.
func boundary(v *viper.Viper, events []task.Event) (string, error) {
	if since := strings.TrimSpace(v.GetString("since")); since != "" {
		return since, nil
	}
	if at, pinned := adoptionBoundary(events); pinned {
		return at, nil
	}
	return "", usagef("this log pins no adoption boundary, and with none every pull request the repository has ever merged is in scope: pass --since, the date before which this repository's work was tracked by hand")
}

// lookup is the forge-backed PRLookup the verbs that ask the forge share.
//
// The ids the board holds go in, both halves of them: what the plans declare
// and what the log has registered. A trailer naming an id from neither names a
// task nothing holds, which is the one thing the lookup reports about a body
// (forge.MergedNamingUnknown), and leaving the log's half out would report
// every pull request of a task registered in the log and declared in no plan.
//
// The concrete type comes back rather than the interface: the lookup answers
// one question task.PRLookup does not ask -- which merged pull requests had
// their bodies edited after they merged, so that no shipment is written from
// one -- and reportEdited is what makes that skip visible.
func lookup(ctx context.Context, v *viper.Viper, s session, events []task.Event, since string) (*forge.Lookup, error) {
	repos := v.GetStringSlice("forge")
	if len(repos) == 0 {
		return nil, usagef("--forge names a repository to ask about, as owner/repo, and may be given more than once: work lands in more than one, and numbers collide across them")
	}
	at, err := time.Parse(time.RFC3339, since)
	if err != nil {
		return nil, usagef("the adoption boundary %q is not an RFC 3339 time: %w", since, err)
	}
	l, err := forge.New(forge.Options{
		Repos: repos,
		Since: at,
		Known: held(s, events),
		Run:   forge.GH(ctx),
	})
	if err != nil {
		// Every refusal New makes is about what it was asked with.
		return nil, usageError{err: err}
	}
	return l, nil
}

// held is every task id this board holds: the ones the plans declare and the
// ones the log has registered, once each and in order.
//
// The two sets overlap almost entirely and neither contains the other. A task
// registered from a review finding has no plan heading (design, "What is left
// to the builder"), and a task the plans declare has no event until somebody
// touches it.
func held(s session, events []task.Event) []string {
	ids := s.ids()
	for i := range events {
		if id := events[i].Task; id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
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
	flags.String("since", "", "the adoption boundary, RFC 3339; the log's own by default (PITMASTER_SINCE)")
}
