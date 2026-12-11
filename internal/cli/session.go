package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/viper"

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
	defs     map[string]task.Def
	findings []task.Finding
	graph    task.Graph
}

// load reads the tracked repository at --ref.
func load(v *viper.Viper) (session, error) {
	repo, ref := v.GetString("repo"), v.GetString("ref")
	cfg, err := task.LoadConfig(repo, ref)
	if err != nil {
		return session{}, err
	}
	defs, findings, err := task.LoadDefs(repo, ref, cfg)
	if err != nil {
		return session{}, err
	}
	graph, findings, err := task.BuildGraph(defs, findings)
	if err != nil {
		return session{}, err
	}
	return session{defs: defs, findings: findings, graph: graph}, nil
}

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

// openLog opens the log for a verb that only reads it.
//
// A log the repository does not hold is an error here, never an empty one.
// An absent log and an empty log are different facts, and the log layer
// returns a distinct error for the first rather than an empty slice for
// exactly this reason (log.go, ErrRefMissing).
func openLog(v *viper.Viper) (*task.Log, error) {
	return task.OpenLog(v.GetString("repo"), task.BranchRef(v.GetString("branch")))
}

// initLog opens the log for a verb that writes to it, creating the branch
// where the repository has none so that a fresh clone has a write path. It is
// idempotent, and no read verb calls it: a read that created the log it
// could not find would turn the absence it has to report into an empty board.
func initLog(v *viper.Viper) (*task.Log, error) {
	return task.InitLog(v.GetString("repo"), task.BranchRef(v.GetString("branch")))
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
