package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// The verbs that write what a task IS: its id, its title, its tags, what it
// depends on, what it conflicts with, and the acceptance criteria that say what
// finishing it means.
// Where it stands is the other half, and it is in verbs.go.
//
// Each of them composes events and hands the whole batch to task.Define, which
// judges it against the board and appends it under one compare-and-swap. That
// is what makes a call atomic: `depend S2 --on S1 --on S3` writes both edges or
// neither, and a file of three hundred tasks whose last one is malformed writes
// none of them. `depend` and `conflict` are the exceptions and hand their events
// to task.Depend and task.Conflict instead, for the one reason below.
//
// What is wrong with a DEFINITION is never a gate's answer. Whether a task may
// be started or accepted is a question about where it stands, asked at the
// moment of the act and answered with a named refusal --force can waive; a
// duplicate id, a cycle, an edge to an id nothing declares is not something an
// override should be able to wave through, so it is an error and the exit code
// is 2 (task/board.go, ErrRejected; exit.go).
//
// Those two alone ask both. What one writes is judged as a definition like any
// other, and then a gate answers for its arriving on work that has already begun
// -- which is a question about where the task stands and so forceable, where
// everything above it is not (task/gate.go, Depend, Conflict).
//
// Every one of them takes --reason, and none of them requires it. An event
// names the task, what happened, who did it and WHY, and the reason the
// definitions moved into the log in the first place is that the log carries an
// actor and a reason per change where a plan file's diff carries neither
// (design, "State" and "Considered and rejected"). A dependency added with no
// reason at all is worse than the line it replaced, which at least sat in a
// pull request with a title. It is optional because capture must not need a
// sentence: a verb that demanded one would collect ".", and an absent reason
// is an absent reason rather than a sentence nobody meant.
//
// What a verb prints does not echo the reason back. The line says what
// changed, in one scannable sentence whose own punctuation already carries a
// colon, and the reason is in the log, which is where it is read.

// newAddCmd puts a task on the board.
func newAddCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add <id> <title>",
		Short: "put a task on the board",
		Long: `add brings a task into existence, with its id and its title.

Capture costs one command and never a pull request. What the task depends on,
what it conflicts with and what finishing it means are the depend, conflict,
criteria and tag verbs, each its own recorded act, and until criteria exist the
task is a draft the board shows rather than something nobody wrote down.
--tag <key>=<value> states a tag at the same time, repeatable, and --priority <n>
its priority, which is 0 for a task nobody gives one.

-f reads a file instead, holding one task:

  id: T-9
  title: the retired-shard check, made real or withdrawn
  tags:
    unit: T
  dependencies: [T-7]
  conflicts: [V-28]
  priority: 10
  criteria:
    - name: shard-sum
      text: the shard column sums all 32 shards
      command: go test ./internal/schedule -run TestShardSum

or a list of them under tasks:, which is how a planning session puts forty on
the board at once. A file may hold several YAML documents separated by ---, each
of them either, and an empty one is nothing: show --spec of several tasks joined
by --- is such a file. All of it is validated whole and written whole: a defect
on the three-hundredth entry leaves nothing written, and the refusal names which
document and entry it was. An unknown key is refused rather than ignored, and so
is one stated twice.

Order does not matter. A dependency or a conflict names any task the board holds
or the file states, above it or below. Dependencies that close a loop are
refused, naming it. A conflict stated on both of its tasks is one conflict.
Priorities and conflicts are written as events of their own, as the prioritize
and conflict verbs write them: a conflict ahead of the task that states it, a
priority behind.

The content is recorded and the path is not, so editing the file afterwards
changes nothing and feeding the same one again is a duplicate-id error rather
than an update. An update is depend, undepend, conflict, unconflict, prioritize,
criteria, tag or untag.

Ids are compared case-insensitively: a board that holds T-9 may not also hold
t-9, and the spelling given here is the one everything echoes back. A removed
task is still a task the board holds, so its id is not free either: restore is
what brings it back.`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			who, err := actor(v)
			if err != nil {
				return err
			}
			tasks, err := added(v, cmd, args)
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			// One reason for the batch: a file of forty tasks is one act somebody
			// took for one reason, and forty sentences typed at a command line
			// would be the same sentence forty times.
			events := task.AddEvents(tasks.defs, who, reason(v))
			if err := task.Define(l, d, events...); err != nil {
				if len(tasks.defs) == 1 {
					// Every message the board makes about one task names it,
					// so a prefix here would say the id a third time.
					return err
				}
				if where, found := tasks.refused(err, events); found {
					return fmt.Errorf("adding %s: %w", where, err)
				}
				return fmt.Errorf("adding the %s in %s: %w",
					count(len(tasks.defs), "task", "tasks"), strings.TrimSpace(v.GetString("file")), err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), addition(tasks.defs))
			return nil
		},
	}
	flags := cmd.Flags()
	flags.StringP("file", "f", "", "a file stating one task or a list of them under tasks:, in each YAML document it holds, or - for standard input")
	flags.StringArray("tag", nil, "<key>=<value> to label the task with, repeatable")
	flags.String("priority", "0", "the task's priority, a whole number, a higher one being more urgent")
	addReasonFlag(cmd)
	return cmd
}

// refused is where the entry is that the board would not take, and whether it was
// one entry's doing: a loop is several tasks' and names them itself.
func (s *statement) refused(err error, events []task.Event) (string, bool) {
	rejection, found := errors.AsType[*task.Rejection](err)
	if !found {
		return "", false
	}
	// The entry is as many in as there are tasks added before the event refused, a
	// conflict being ahead of the task that states it (task.AddEvents).
	at := 0
	for i := range events[:rejection.At] {
		if events[i].Kind == task.Added {
			at++
		}
	}
	return s.where[at], true
}

// added is the tasks the call states: the file it names, or the id and title on
// the command line.
//
// A flag the call cannot act on is refused rather than ignored. Reading an id
// beside a file, or a --tag beside a file that states its own tags, and acting
// on one of them anyway, is how a caller learns that pitmaster took half of
// what it said.
func added(v *viper.Viper, cmd *cobra.Command, args []string) (statement, error) {
	src := strings.TrimSpace(v.GetString("file"))
	tags, err := repeated(cmd, "tag")
	if err != nil {
		return statement{}, err
	}
	switch {
	case src == "" && len(args) == 0:
		return statement{}, usagef("add takes a task's id and its title, or -f naming a file that states one task or a list of them")
	case src != "" && len(args) > 0:
		return statement{}, usagef("add reads the task from %s, so the id and title given here would be ignored", src)
	case src != "" && len(tags) > 0:
		return statement{}, usagef("add reads the task from %s, its tags included, so --tag would be ignored", src)
	case src != "" && cmd.Flags().Changed("priority"):
		return statement{}, usagef("add reads the task from %s, its priority included, so --priority would be ignored", src)
	case src != "":
		return readTasks(src, cmd.InOrStdin())
	case len(args) < 2:
		return statement{}, usagef("a task goes on the board with a title, and none was given")
	}
	id, title := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
	switch {
	case id == "":
		return statement{}, usagef("a task goes on the board under an id, and none was given")
	case title == "":
		return statement{}, usagef("a task goes on the board with a title, and none was given")
	}
	labels, err := pairs(tags, "--tag")
	if err != nil {
		return statement{}, err
	}
	urgency, err := priority(cmd, "priority")
	if err != nil {
		return statement{}, err
	}
	return statement{defs: []task.Def{{ID: id, Title: title, Tags: labels, Priority: urgency}}}, nil
}

// addition is what an add that landed says: the task and its title, or the
// count and every id, so that a file somebody did not write themselves can be
// read back against what they expected.
func addition(defs []task.Def) string {
	if len(defs) == 1 {
		return fmt.Sprintf("added %s: %s", task.Safe(defs[0].ID), task.Safe(defs[0].Title))
	}
	ids := make([]string, 0, len(defs))
	for _, def := range defs {
		ids = append(ids, task.Safe(def.ID))
	}
	return fmt.Sprintf("added %s: %s", count(len(defs), "task", "tasks"), strings.Join(ids, ", "))
}

// newDependCmd makes a task wait for another.
//
// It asks a gate, which is why it does not go through task.Define: what a task
// depends on is part of what it IS, and an edge arriving on work that has
// already begun is a question about where the task stands (task/gate.go,
// Depend).
func newDependCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "depend <id> --on <other>",
		Short: "make a task wait for another",
		Long: `depend records that a task waits on another, as its own act.

A dependency is one task id and nothing else: it must be done before this task
may start -- not merged, not shipped, done. The id must be one the board
already holds, because an edge to an id nothing declares holds the task for
ever with nothing naming what is missing, and an edge that would close a cycle
is refused where it is written rather than reported later by something that
reads the graph. An edge onto a removed task is refused too, nobody being about
to finish it: restore it first.

--on is repeatable, and every edge it names is written in one act: either all
of them or none. It is repeated rather than given as one comma-separated
value because a comma is a character a task id may hold, and a list cut on one
would quietly make two ids out of one.

An edge declared on an unfinished task by a task whose own work has already
begun is refused, as violated:<other>. Such an edge is broken the moment it
exists -- the task is already past the gate the edge would have held it at --
and before this it was accepted in silence and bit at the close, a long way from
the line that caused it. --force <why> waives it and records the override, which
leaves the task marked !forced, exactly as a forced start on a blocked task
does: the state reached is the same one either way.

It waives that and nothing else. The acceptance gate still refuses the blocked
dependency the edge creates, because waiting for it is the whole point of
declaring it.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			on, err := edges(cmd, "on", "the dependency is on")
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
			b := d.Board()
			waived, err := task.Depend(l, d, id, on, who, reason(v), force)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			override(out, b, id, waived, force)
			fmt.Fprintf(out, "added %s to %s: %s\n",
				count(len(on), "dependency", "dependencies"), defined(b, id), named(b, on))
			return nil
		},
	}
	cmd.Flags().StringArray("on", nil, "a task to wait for, repeatable")
	addReasonFlag(cmd)
	addForceFlag(cmd)
	return cmd
}

// newUndependCmd drops an edge.
func newUndependCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "undepend <id> --on <other>",
		Short: "drop a dependency, as its own recorded act",
		Long: `undepend removes an edge the task holds.

Nothing is erased. The event that put the dependency there stays in the log
and stays readable, and what changes is the set the fold accumulates: a
prerequisite that was real on Monday and was dropped on Wednesday is a true
account of what happened.

An edge the task does not hold is an error. The fold would apply such an event
as a no-op and nothing downstream would ever report it, and an act that
changes nothing is a mistyped id nearly every time.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			on, err := edges(cmd, "on", "the dependency is on")
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			b := d.Board()
			if err := task.Define(l, d, task.UndependEvent(id, on, who, reason(v))); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed %s from %s: %s\n",
				count(len(on), "dependency", "dependencies"), defined(b, id), named(b, on))
			return nil
		},
	}
	cmd.Flags().StringArray("on", nil, "a dependency to remove, repeatable")
	addReasonFlag(cmd)
	return cmd
}

// newConflictCmd keeps two tasks from being in progress together.
//
// It asks a gate as depend does and goes to task.Conflict for the same reason.
func newConflictCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "conflict <id> --with <other>",
		Short: "keep two tasks from being in progress together",
		Long: `conflict records that two tasks may not be in progress at the same time.

It is for two tasks that change the same code. Neither waits for the other, so
either may go first, and while one is in progress start refuses the other as
conflict:<id>. The board shows the one held as blocked, and says by what. That
ends when the task in progress is closed, when its work merges, or when stop
gives it back; one whose acceptance is retracted is in progress again and holds
the other again. A task whose own work has merged is not held: starting it is how
finished work comes to be accepted.

A conflict is symmetric. It is declared once, on either of the two, and show and
history carry it on both; unconflict drops it from either. It is not a
dependency: it makes no cycle, and it does not keep a task from being removed.

--with is repeatable, and every conflict it names is written in one act: either
all of them or none. A conflict of a task with itself, with an id the board does
not hold, or one the two already have is an error, and so is one where either of
the two was removed.

Between two tasks that are both in progress it is refused, as violated:<other>:
what it forbids is already so. --force <why> waives that and records the
override, which leaves the task marked !forced. Both stay in progress, and the
next start of either meets the conflict like any other. The other way past is to
stop one of them first.

Two starts at the same moment through one repository cannot both land. Two
clones can each start one, and neither sees the other's until one of them pulls:
the board is a branch, and a copy knows what it last took.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			with, err := edges(cmd, "with", "the conflict is with")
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
			b := d.Board()
			waived, err := task.Conflict(l, d, id, with, who, reason(v), force)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			override(out, b, id, waived, force)
			fmt.Fprintf(out, "%s now conflicts with %s\n", defined(b, id), named(b, with))
			return nil
		},
	}
	cmd.Flags().StringArray("with", nil, "a task it may not be in progress beside, repeatable")
	addReasonFlag(cmd)
	addForceFlag(cmd)
	return cmd
}

// newUnconflictCmd drops a conflict.
func newUnconflictCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "unconflict <id> --with <other>",
		Short: "drop a conflict, as its own recorded act",
		Long: `unconflict lets two tasks be in progress together again.

Either of the two may be named first, whichever the conflict was declared on:
there is one conflict and dropping it drops it for both. --with is repeatable.

Nothing is erased, as with undepend: the event that declared the conflict stays
in the log. One the two do not have is an error, an act that changes nothing
being a mistyped id nearly every time. It works on a removed task.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			with, err := edges(cmd, "with", "the conflict is with")
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			b := d.Board()
			if err := task.Define(l, d, task.UnconflictEvent(id, with, who, reason(v))); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s no longer conflicts with %s\n", defined(b, id), named(b, with))
			return nil
		},
	}
	cmd.Flags().StringArray("with", nil, "a task to drop the conflict with, repeatable")
	addReasonFlag(cmd)
	return cmd
}

// edges is the other tasks a call names under a repeated flag, which the verbs
// that relate two tasks all read the same way. subject finishes the sentence a
// call that named none is refused with.
func edges(cmd *cobra.Command, flag, subject string) ([]string, error) {
	ids, err := repeated(cmd, flag)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, usagef("--%s names the task %s, and none was given", flag, subject)
	}
	return ids, nil
}

// newPrioritizeCmd says how much a task matters beside the others.
func newPrioritizeCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "prioritize <id> --to <n>",
		Short: "set a task's priority, which orders what next lists",
		Long: `prioritize sets how much a task matters beside the others.

--to is a whole number, and a higher one is more urgent. A task nobody gave a
priority has 0, so a negative one puts a task behind all of those. It replaces
what the task had, and what it was before stays in the log with who set it and
why.

It is what next sorts by, and nothing else: no gate reads it, and a task of a low
priority starts like any other. What an urgent task waits for need not be raised
by hand. next counts a task as the highest among itself and everything waiting
for it.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			if !cmd.Flags().Changed("to") {
				return usagef("--to is required: it is the priority the task gets")
			}
			to, err := priority(cmd, "to")
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			if err := task.Define(l, d, task.PriorityEvent(id, to, who, reason(v))); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "set the priority of %s to %d\n", defined(d.Board(), id), to)
			return nil
		},
	}
	cmd.Flags().String("to", "", "the priority, a whole number, a higher one being more urgent")
	addReasonFlag(cmd)
	return cmd
}

// priority reads the priority a flag states, and 0 where it was not given.
//
// It is read off the flag and not through viper: a PITMASTER_PRIORITY left in an
// environment would give one to every task added there, with nothing on the
// command line to say so.
func priority(cmd *cobra.Command, name string) (int64, error) {
	text, err := cmd.Flags().GetString(name)
	if err != nil {
		return 0, fmt.Errorf("reading --%s: %w", name, err)
	}
	if !cmd.Flags().Changed(name) {
		return 0, nil
	}
	n, err := task.ParsePriority(text)
	if err != nil {
		return 0, usagef("--%s: %w", name, err)
	}
	return n, nil
}

// newCriteriaCmd says what finishing a task means.
func newCriteriaCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "criteria <id> --name <name> --text <text>",
		Short: "say what finishing a task means",
		Long: `criteria writes the acceptance criteria a close has to answer.

Until a task has one, the start gate holds it: nobody has written down what
finishing it would mean. Each criterion carries a name of its own, because a
result that referred to one by position would mean that inserting one silently
renumbered every reference already recorded.

The two forms differ in what they state. --name, with --text and an optional
--command, states ONE criterion and ADDS it to the list; a name the task
already declares is refused, since an answer already recorded is filed under
that name and would then stand against text that had moved under it. -f states
the WHOLE list and replaces it, which is how a criterion is rewritten or
dropped:

  criteria:
    - name: shard-sum
      text: the shard column sums all 32 shards
      command: go test ./internal/schedule -run TestShardSum
    - name: withdrawn
      text: if the check is withdrawn instead, README.md says so

The file names no task: the id on the command line is what says which. The
list may not be emptied, a task with no criteria being one nobody may start,
and it may not change at all under an acceptance that was pinned to it --
withdraw the judgment first.

pitmaster never runs a command. The command is carried so that the obligation
says what would answer it; running it, and judging what it said, is the
closer's.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			who, err := actor(v)
			if err != nil {
				return err
			}
			// Read before the log: a malformed call must not spend a read on
			// a typo.
			asked, whole, err := stated(v, cmd.InOrStdin())
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			b := d.Board()
			criteria, err := settled(b, id, asked, whole)
			if err != nil {
				return err
			}
			if err := task.Define(l, d, task.CriteriaEvent(id, criteria, who, reason(v))); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), obligations(b, id, asked, whole, criteria))
			return nil
		},
	}
	flags := cmd.Flags()
	flags.StringP("file", "f", "", "a file stating the whole criteria: list, or - for standard input")
	flags.String("name", "", "the name a result answers this criterion by")
	flags.String("text", "", "what the criterion asks for")
	flags.String("command", "", "the check that settles it, which pitmaster records and never runs")
	addReasonFlag(cmd)
	return cmd
}

// stated is the criteria the call states, and whether it states the whole list.
func stated(v *viper.Viper, stdin io.Reader) (criteria []task.Criterion, whole bool, err error) {
	src := strings.TrimSpace(v.GetString("file"))
	name := strings.TrimSpace(v.GetString("name"))
	text := strings.TrimSpace(v.GetString("text"))
	command := strings.TrimSpace(v.GetString("command"))
	switch {
	case src != "" && (name != "" || text != "" || command != ""):
		return nil, false, usagef("criteria states the whole list from %s, so --name, --text and --command would be ignored", src)
	case src != "":
		criteria, err = readCriteria(src, stdin)
		return criteria, true, err
	case name == "" && text == "" && command == "":
		return nil, false, usagef("criteria takes --name and --text, or -f naming a file that states the whole list")
	case name == "":
		return nil, false, usagef("--name is required: a result answers a criterion by name")
	case text == "":
		return nil, false, usagef("--text is required: nothing else says what the criterion asks for")
	}
	return []task.Criterion{{Name: name, Text: text, Command: command}}, false, nil
}

// settled is the list the event carries: the one the file stated, or the task's
// own with one criterion added.
//
// Both forms write the whole list, CriteriaSet carrying no other shape, and
// what differs is where the list came from. The one-criterion form reads the
// board, which is the same read the batch is judged against and the same tip it
// is appended at, so nothing can slip in between.
func settled(b task.Board, id string, asked []task.Criterion, whole bool) ([]task.Criterion, error) {
	if whole {
		return asked, nil
	}
	def, declared := b.Def(id)
	if !declared {
		// task.Define refuses this, naming the board's own answer; returning
		// the list unchanged lets it.
		return asked, nil
	}
	if _, held := def.Criterion(asked[0].Name); held {
		return nil, rejectionf("%s already declares a criterion called %s, and the answer to one is filed under its name: -f states the whole list, which is how one is rewritten",
			defined(b, id), task.Safe(asked[0].Name))
	}
	return append(slices.Clone(def.Criteria), asked...), nil
}

// obligations is what a criteria call that landed says: the one it added, or
// the whole list it set, every criterion by the name a result answers it under.
func obligations(b task.Board, id string, asked []task.Criterion, whole bool, criteria []task.Criterion) string {
	did, listed := "added", asked
	if whole {
		did, listed = "set", criteria
	}
	names := make([]string, 0, len(listed))
	for _, c := range listed {
		names = append(names, task.Safe(c.Name))
	}
	preposition := "to"
	if whole {
		preposition = "on"
	}
	return fmt.Sprintf("%s %s %s %s: %s",
		did, count(len(listed), "criterion", "criteria"), preposition, defined(b, id), strings.Join(names, ", "))
}

// newTagCmd labels a task.
func newTagCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tag <id> <key>=<value> [<key>=<value> ...]",
		Short: "label a task, any number of pairs at once",
		Long: `tag sets key: value pairs on a task, with Kubernetes label semantics.

A tag is the only classification a task has. The board groups by any tag's key
-- "unit" where nobody names another -- and filters on any pair.

Every pair given is set in one act, and a key the task already carries takes
the new value. A key named twice in one call is refused: one act sets a tag
once, and a map would take the last of them with nothing to say which. A value
may be empty -- a tag that marks rather than measures -- but a pair with no =
at all is not a pair.`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			who, err := actor(v)
			if err != nil {
				return err
			}
			tags, err := pairs(args[1:], "tag")
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			b := d.Board()
			if err := task.Define(l, d, task.TagEvent(args[0], tags, who, reason(v))); err != nil {
				return err
			}
			// The event's own rendering, which is sorted, so one set of tags
			// reports in one order whatever order they were typed in.
			set := make([]string, 0, len(tags))
			for _, t := range task.TagsOf(tags) {
				set = append(set, task.Safe(t.Key)+"="+task.Safe(t.Value))
			}
			fmt.Fprintf(cmd.OutOrStdout(), "set %s on %s: %s\n",
				count(len(set), "tag", "tags"), defined(b, args[0]), strings.Join(set, ", "))
			return nil
		},
	}
	addReasonFlag(cmd)
	return cmd
}

// newUntagCmd removes a label.
func newUntagCmd(v *viper.Viper) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "untag <id> <key>",
		Short: "remove a label, as its own recorded act",
		Long: `untag removes tag keys from a task, several at once.

The key is what identifies a tag, so a removal names the key and not the
value: one that had to repeat the value would refuse to remove a tag whose
value the caller misremembered.

A key the task does not carry is an error, as an edge it does not hold is: the
fold would apply the event as a no-op and nothing would ever report it.
Nothing is erased either way -- the event that set the tag stays in the log.`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			who, err := actor(v)
			if err != nil {
				return err
			}
			keys, err := once(args[1:], "untag")
			if err != nil {
				return err
			}
			l, d, err := opened(v)
			if err != nil {
				return err
			}
			b := d.Board()
			if err := task.Define(l, d, task.UntagEvent(args[0], keys, who, reason(v))); err != nil {
				return err
			}
			shown := make([]string, 0, len(keys))
			for _, key := range keys {
				shown = append(shown, task.Safe(key))
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed %s from %s: %s\n",
				count(len(keys), "tag", "tags"), defined(b, args[0]), strings.Join(shown, ", "))
			return nil
		},
	}
	addReasonFlag(cmd)
	return cmd
}

// reason is why the act was done, as the event records it: free text, never
// required, and recorded exactly as it was typed. See this file's head for why
// every definition verb takes one and why none of them insists.
func reason(v *viper.Viper) string { return strings.TrimSpace(v.GetString("reason")) }

// addReasonFlag gives a definition verb the flag that records why, so that one
// wording and one environment variable serve all of them.
func addReasonFlag(cmd *cobra.Command) {
	cmd.Flags().String("reason", "", "why this was done, recorded on the event (PITMASTER_REASON)")
}

// repeated reads a flag given more than once, from the command rather than
// through viper.
//
// It is the one place this layer goes around viper, and the reason is
// measurable: viper renders a repeated flag as `[a,b]` and reads it back as
// comma-separated values, while a task id may legitimately hold a comma
// (task/def.go, ValidID refuses whitespace and the refusal separator, and
// nothing else). A value that round-tripped through viper would be cut in two,
// which is the ambiguity a repeated flag was chosen over a comma list to avoid.
// Neither flag has an environment or config form as a result, and neither wants
// one.
func repeated(cmd *cobra.Command, name string) ([]string, error) {
	values, err := cmd.Flags().GetStringArray(name)
	if err != nil {
		return nil, fmt.Errorf("reading --%s: %w", name, err)
	}
	return values, nil
}

// pairs reads <key>=<value> arguments into the tags they name.
//
// Nothing is trimmed. A key or a value padded with a space is refused by
// ValidTag with a message naming the character, which says more than silently
// accepting what somebody did not type.
func pairs(args []string, what string) (map[string]string, error) {
	tags := make(map[string]string, len(args))
	for _, arg := range args {
		key, value, found := strings.Cut(arg, "=")
		switch {
		case !found:
			return nil, usagef("%s reads <key>=<value>, and %s is not a pair", what, task.Shown(arg))
		case key == "":
			return nil, usagef("%s %s names no key", what, task.Shown(arg))
		}
		if _, dup := tags[key]; dup {
			return nil, usagef("%s names %s twice, and one act sets a tag once", what, task.Safe(key))
		}
		tags[key] = value
	}
	return tags, nil
}

// once refuses an argument given twice, for the verbs that take a list of bare
// names. Two of one name in one act is a line somebody typed twice, and
// reporting two removals of one tag would be a count nothing supports.
func once(args []string, what string) ([]string, error) {
	for i, arg := range args {
		if slices.Contains(args[:i], arg) {
			return nil, usagef("%s names %s twice, and one act removes it once", what, task.Safe(arg))
		}
	}
	return args, nil
}

// defined is the spelling the board holds a task under, which is what
// everything echoes back: `show t-9` finds T-9, and T-9 is what is printed.
// The caller's own spelling stands in for a task the board does not hold,
// which is every `add`.
func defined(b task.Board, id string) string {
	if def, declared := b.Def(id); declared {
		return task.Safe(def.ID)
	}
	return task.Safe(id)
}

// named lists task ids in the spelling the board defined them under.
func named(b task.Board, ids []string) string {
	shown := make([]string, 0, len(ids))
	for _, id := range ids {
		shown = append(shown, defined(b, id))
	}
	return strings.Join(shown, ", ")
}

// count renders "1 dependency" and "2 dependencies", so that what a verb
// reports reads as a sentence rather than as a report with a plural bug in it.
func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
