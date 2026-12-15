# pitmaster

[![ci](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml/badge.svg)](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/jhoblitt/pitmaster/badge)](https://scorecard.dev/viewer/?uri=github.com/jhoblitt/pitmaster)

pitmaster records what happened to a task and derives the rest. A status is
never stored and never inferred from something that merged: it is the fold of
an append-only, content-addressed event log on a branch of the repository the
tasks belong to. Everything about a task lives in that log too — its id, its
title, its tags, what it depends on, and the acceptance criteria that say what
finishing it means — and pitmaster's own commands are the only thing that
writes any of it. A task cannot start until its dependencies are done and
somebody has written down what finishing it means, and every override of a
gate is a line in the log rather than an absence. It is driven by a person at
a terminal and by an agent under instruction, and it keeps no state outside
the repository it tracks.

## Install

`make build` links `bin/pitmaster`. Run the built binary rather than
`go run`: reading a board should not wait for a compile.

## Usage

The verbs split by whether they are about one task, which is also the split in
what they take: an id, or nothing.

```
Working on a task:
pitmaster add <id> <title>              put a task on the board
pitmaster add -f tasks.yaml             ... or a file holding one task or many
pitmaster depend <id> <on>              make one task wait for another
pitmaster undepend <id> <on>            drop that edge
pitmaster criteria <id> -f file.yaml    say what finishing it means
pitmaster tag <id> key=value            label it
pitmaster start <id>                    start it, through the start gate
pitmaster stop <id> --reason R          hand it back unstarted
pitmaster record -f result.yaml         answer one acceptance criterion
pitmaster close <id>                    accept it, through the acceptance gate
pitmaster retract <id> --reason R       withdraw an acceptance
pitmaster force <start|close> <id> --overrides <refusal> --reason R
pitmaster show <id>                     print one task as YAML, read-only

The board and the record:
pitmaster init                          create the event log branch
pitmaster status [--tag k=v] [--output yaml]
pitmaster push                          publish the log to the remote
pitmaster sync --forge owner/repo       record what has merged
pitmaster reconcile --forge owner/repo  report where two records disagree
pitmaster check --body <file|->         judge one pull request's trailer
```

### Starting from nothing

A board comes into existence once, deliberately:

```console
$ pitmaster init
created the log on pitmaster-state, at 4f0b2c9
```

`init` is the only verb that creates the log branch. Every other verb opens
it and none of them creates it, because an absent log and an empty one are
different facts: a write that created what it could not find would turn a
mistyped `--branch` into a second, empty board beside the real one, with
nothing to say so.

Then the first task:

```console
$ pitmaster add T-11 "the harness's own README"
added T-11: the harness's own README
```

### Adding tasks

`add <id> <title>` is the cheap form, for a task you have just thought of. It
puts the task on the board as a `draft`: nobody has said what finishing it
would mean, so nobody may start it yet.

For anything real, write the task out and feed it in. YAML goes in both
directions, with the same key names coming out as going in:

```yaml
# t-9.yaml
id: T-9
title: the scheduler's retired-shard check, made real or withdrawn
tags:
  unit: T
  area: tooling
dependencies: [T-7]
criteria:
  - name: shard-sum
    text: the shard column sums all 32 shards and the verdict function reads it
    command: go test ./internal/schedule -run TestShardSum
  - name: scripts
    text: verdicts.sh and summarise.sh read the new line format
    command: bash hack/verdicts.sh --check
  - name: withdrawn
    text: if the check is withdrawn instead, README.md says so
```

```console
$ pitmaster add -f t-9.yaml
added T-9: the scheduler's retired-shard check, made real or withdrawn
```

Every id under `dependencies` has to be one the board already holds, and every
criterion carries a name of its own: a result that referred to a criterion by
its position would mean that inserting one silently renumbered every reference
already recorded.

The same file may hold a list instead of one task, which is how a planning
session puts forty on the board at once. **A list is validated whole and
written whole**: a defect on the three-hundredth line leaves nothing written,
rather than two hundred and ninety-nine tasks and no way to tell which.

```console
$ pitmaster add -f phase-3.yaml
added 40 tasks
```

Three things about files, which matter more than they look:

- **An unknown key is refused.** A misspelled key that was silently ignored
  would leave a field empty and nobody would notice.
- **The content is recorded, never the path.** Nothing stores where the file
  was. Editing or deleting it afterwards changes nothing.
- **Re-running a file is a duplicate-id error, not an update.** An update is
  `depend`, `undepend`, `criteria` or `tag` — each its own recorded act.

### The lifecycle

`start` asks the start gate: is every dependency done, and does the task have
acceptance criteria at all?

```console
$ pitmaster start T-9
started T-9
```

```console
$ pitmaster show t-9
id: T-9
title: the scheduler's retired-shard check, made real or withdrawn
state: in_progress
tags:
  unit: T
  area: tooling
dependencies:
  - id: T-7
    state: done
criteria:
  - name: shard-sum
    text: the shard column sums all 32 shards and the verdict function reads it
    command: go test ./internal/schedule -run TestShardSum
    answered: false
  - name: scripts
    text: verdicts.sh and summarise.sh read the new line format
    command: bash hack/verdicts.sh --check
    answered: false
  - name: withdrawn
    text: if the check is withdrawn instead, README.md says so
    answered: false
```

An id is compared case-insensitively — `show t-9` finds `T-9`, and a board may
not hold both — and the defined spelling is what is echoed back. `show` emits
derived fields that `add` will not accept, `state` among them, so its output
does not round-trip; `show --spec` emits the settable subset.

A result is recorded when it happens, not assembled at the end:

```yaml
# shard-sum.yaml
task: T-9
results:
  - criterion: shard-sum
    tree: 9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc
    data:
      exit: 0
      tail: |
        ok  example.com/scheduler/internal/schedule  4.1s
```

```console
$ pitmaster record -f shard-sum.yaml
recorded 1 result for T-9: shard-sum

$ pitmaster show t-9
id: T-9
state: in_progress
criteria:
  - name: shard-sum
    text: the shard column sums all 32 shards and the verdict function reads it
    command: go test ./internal/schedule -run TestShardSum
    answered: true
  - name: scripts
    text: verdicts.sh and summarise.sh read the new line format
    command: bash hack/verdicts.sh --check
    answered: false
  - name: withdrawn
    text: if the check is withdrawn instead, README.md says so
    answered: false
```

`criterion` must name a criterion the task declares. `tree` is optional, and is
verified to resolve in the repository where it is given — a task with no code
has no tree, and requiring one would mean an empty field or a lie, but where
there is one, "the tests passed" has a referent somebody can check out and
re-run. `data` is required, non-empty, and never interpreted: a result may say
anything, and it may not say nothing. A criterion no command settles is
answered the same way, with whatever does say it holds — an
`attest: the check was made real, and README.md no longer claims otherwise`,
or a `pr: owner/repo#742` and a `setting: required status checks`.

Recording the same criterion twice is **not** an error. An event is appended,
the later answer is the one the gate reads, and the earlier one stays in the
log: a criterion that failed on Monday and passed on Wednesday is a true
account of what happened.

`close` asks the acceptance gate: is every acceptance criterion answered?

```console
$ pitmaster close t-9
pitmaster: the gate refused: close:uncovered:scripts, close:uncovered:withdrawn
  two acceptance criteria have no result, so nothing says they hold
```

```console
$ pitmaster record -f scripts.yaml
recorded 1 result for T-9: scripts

$ pitmaster record -f withdrawn.yaml
recorded 1 result for T-9: withdrawn

$ pitmaster close t-9
accepted T-9 against 3 results
```

`close -f` is shorthand for recording the rest and accepting in one act, so
the two verbs differ only in what they do when the last criterion is answered:
`record` stops, `close` accepts. A criterion may not change after a close
without a retraction first, which is why a result does not echo the command
back: the criterion's name identifies it and the task holds it, so there is no
drift to capture.

`stop` hands a started task back, and `retract` withdraws an acceptance. Both
take a `--reason`, because the next reader's question is why.

### Dependencies

A dependency is one task id and nothing else, and it must name a task the
board already holds:

```console
$ pitmaster depend T-10 T-9
T-10 now depends on T-9
```

Each dependency must be **done** before the task may start — not merged, not
shipped, done. A dependency on a task nobody has added is an error rather than
a placeholder, and so is an edge that closes a cycle; both are refused when
they are written, rather than reported later by something that reads the graph.

What the start gate does with it:

```console
$ pitmaster start T-10
pitmaster: the gate refused: start:blocked:T-9
  T-9 is in progress, and a dependency releases when it is done
```

Both gates answer with named refusals — `start:blocked:T-9`,
`start:incomplete`, `close:uncovered:scripts` — and the name is what an
override has to quote. `undepend T-10 T-9` drops the edge again, as its own
recorded act.

### Tags

Tags are `key: value` pairs with Kubernetes label semantics, any number of
them. A unit is a tag and not a field: which unit a task belongs to is
something somebody states, not something derived from which file a heading was
filed under.

```console
$ pitmaster tag T-11 unit=T area=docs
tagged T-11: area=docs unit=T
```

The board filters by any of them: `pitmaster status --tag unit=T` renders the
tasks carrying that tag and no others.

### Reading the board

```console
$ pitmaster status
board  ████████▒▒▒▒▒▒▒▒░░░░░░░░░░░░░░░░░░░░░░░░  1 of 5 accepted (20%), 1 merged and unaccepted, 1 in progress

  █ accepted   ▒ merged and unaccepted   ░ not merged

  █ T-7   done         the verdict function's shard column
  ▒ T-8   shipped      the summariser's new line format      merged, unaccepted
  ░ T-9   in_progress  the scheduler's retired-shard check   session-3
  ░ T-10  blocked      the retired-shard column's totals     waits on T-9
  ░ T-11  draft        the harness's own README
```

Status is not a field anywhere. It is the fold of the log. The right-hand
column is what the status turns on: the actor that started an `in_progress`
task, the dependency a `blocked` one waits on.

| State | Means |
| --- | --- |
| `draft` | on the board, with no acceptance criteria yet |
| `blocked` | has criteria, and a dependency is not done |
| `ready` | has criteria, dependencies done, nobody has started it |
| `in_progress` | started |
| `shipped` | merged, and nobody has accepted it |
| `done` | accepted against its criteria |

Two of those look alike from a distance and call for opposite work. A
`blocked` task waits on somebody else: the board names the dependency, and the
answer is to finish it or to override the refusal. A `draft` waits on *you* —
nothing holds it except that nobody has written its acceptance criteria, so
`criteria` is the answer and there is nobody to wait for. `show` says which of
the two a task is, and `status --output yaml` says it to a caller.

`shipped` exists because work that merged is not work that was accepted. A
pull request can land a task's code and leave its tests unwritten, its
documentation absent and its owner unaware, so merging never advances a task
to `done`.

Where pitmaster cannot tell whether a task may start, it holds the task. The
cost of holding a task that was startable is a question somebody answers; the
cost of releasing one that was not is the failure this tool exists to prevent.

### The escape hatch

Any gate can be overridden, and an override is never silent. T-10 above waits
on T-9, and the work turns out not to need it. `force` records that one named
refusal was overridden and **does not act on it**:

```console
$ pitmaster force start T-10 --overrides start:blocked:T-9 \
    --reason "T-9's remaining work is documentation, which T-10 does not touch"
recorded the override of start:blocked:T-9 on T-10: T-9's remaining work is documentation, which T-10 does not touch

$ pitmaster start T-10
started T-10
```

The act that follows is an ordinary one that finds the refusal covered.
Keeping the two apart is what makes an exception a line in the log rather than
a flag on a command.

The refusal named has to be one the gate actually raised, so an override
cannot be written against a refusal nobody met. It covers that one refusal and
no other — a force over `start:blocked:T-9` does nothing about
`start:incomplete` — and **it lapses on its own** once the gate stops raising
what it names. That is what keeps the hatch from becoming the route.
`reconcile` reports an override that should have lapsed and has not.

### Publishing, and what the forge says

The log is the state, so a board nobody published exists on one machine only:

```console
$ pitmaster push
refs/heads/pitmaster-state
  local   4f0b2c9
  remote  4f0b2c9
```

`sync --forge owner/repo` asks the forge what has merged and records it, which
is the only way a task becomes `shipped`: a shipment is derived and never
asserted. `reconcile --forge owner/repo` compares the log against the forge and
reports where two records of reality disagree — a merged pull request whose
trailer names a task the board does not hold, work merged and never accepted,
criteria that moved after an acceptance pinned them, an override that should
have lapsed. A disagreement is not malformed data: it wants a person rather
than a fix. `check --body <file|->` judges one pull request's trailer and runs
no repository-wide reconciliation.

A `Task: <id>` trailer is an **enrichment, never an obligation**. Most changes
to a repository are nobody's scheduled task — a typo fix, a dependency bump,
somebody's one-off — and a pull request that names no task produces nothing at
all, at any severity. Where a trailer is present, the task it names must be one
the board holds and must have been started. A task likewise need not merge
anything: reconfiguring a repository's settings completes without a pull
request, and nothing about a close consults a merge.

Both verbs work to an **adoption boundary**, the time before which the work was
tracked by hand. A log whose first event pins one needs no telling again;
otherwise `--since` says it, and with no boundary in either place both verbs
refuse rather than read every merge the repository has ever had.

### Settings

`--repo` is the repository, `--branch` the branch the log lives on
(`pitmaster-state`), and `--actor` who the events record. Every flag reads
`PITMASTER_<FLAG>` from the environment and a `--config` file too, in that
order of precedence: flags, then the environment, then the file, then the
defaults.

### Exit codes

Exit codes are contract, because a script has to tell an answer from a mistake:

| Code | Meaning |
| --- | --- |
| `0` | it did what it was asked |
| `1` | refused: a gate said no, or a reconciliation found two records disagreeing |
| `2` | the call was malformed: a verb or a flag that does not exist, a missing argument, a force naming neither a reason nor a refusal |
| `3` | pitmaster could not carry it out: no log on the branch, a ref that does not exist, git or the forge failed |

`status` on a missing log exits `3` and prints nothing. An absent log and an
empty log are different facts, and a clean board printed for the first is the
most convincing lie this tool could tell.

## For agents

Everything here is a rule, not advice.

**Every change to task state goes through a `pitmaster` command.** There is no
second writer and no back door. What a task *is* — its id, title, tags,
dependencies and acceptance criteria — is state as much as whether it has
started, so `add`, `depend`, `undepend`, `criteria` and `tag` are how those
change, every time.

**Never edit a file to change what a task is.** pitmaster does not read a
repository's plan files, indexes or generated graphs, and none of them holds
authority over anything a gate consults. Editing a plan file to add a
dependency does not add a dependency: it writes a sentence nothing will ever
read, while the graph it was meant to change stays exactly as it was and the
start gate goes on answering the old question. That is not a shortcut, it is a
defect — the work then proceeds against a prerequisite nobody recorded, and the
first sign of it is a task that was never held when it should have been. Keep
writing a repository's plan prose for the people doing the work, and do not
mistake it for the board.

**Never push a commit to the log branch by hand**, and never rewrite its
history. pitmaster refuses to operate on a log whose head it did not write, so
a hand-made commit does not quietly become state: it stops the board for
everybody until somebody undoes it.

**A `-f` file is input, not state.** Write it, feed it, forget it: the content
is recorded and the path is not, so editing it afterwards changes nothing and
feeding the same `add` file again is a duplicate-id error rather than an
update. No file anywhere holds the board, so there is nothing to keep in step
with it and nothing to regenerate.

**Record each result when you get it.** `record` names the tree the run
actually happened against. Evidence assembled at close time is a claim about
runs whose output nobody still has, against trees that have since moved.

**Read `show` before you close.** The acceptance gate counts answers; it does
not read them. You are the thing that checks them.

**A refusal is an answer, and exit `1` is not an error to retry.** The one
sanctioned route past a gate is `force`, which names the single refusal it
overrides and records why, in words a person will read later. Anything else
that arrives at the state you wanted is a bypass, however it is spelled.

**Say who you are.** `--actor` is provenance on every event. It is what makes
the record attributable afterwards, and nothing in the tool compares two actors
or decides anything from them.

## What pitmaster does not do

**It does not run a criterion's command.** A multi-minute build would queue
behind whatever lock the host uses, and would run against a tree some other
change may have broken. A close records a run that already happened.

**It does not verify a result.** `exit: 0` sits inside `data`, which the tool
does not read. The acceptance gate checks that every criterion has an answer
and that any tree named resolves; it does not check that the answer is good,
and `exit: 1` is as acceptable to it as `exit: 0`. What checks the answers is a
person reading `show` before closing. The gate is bookkeeping, and nothing
here implies otherwise.

**It is not a security boundary.** A closer supplies its own evidence and types
its own actor. Nothing may be built on two actors differing, because one
credential can spell either. The guarantee is a record of who said what, not
proof that they were entitled to say it.

**It does not read a repository's documentation.** Plan files, indexes and
generated graphs hold no authority. Editing one changes nothing pitmaster
consults.

## Development

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/);
commitlint enforces this on every pull request. Every GitHub Action is pinned
to a commit SHA: run `pinact run` after editing a workflow and `actionlint`
before committing it. Where a `Makefile` is present, `make check` is the local gate,
`make tools` installs the pinned linter, and that pin lives in the `Makefile`.

## License

[Apache-2.0](LICENSE)
