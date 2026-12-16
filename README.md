# pitmaster

[![ci](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml/badge.svg)](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/jhoblitt/pitmaster/badge)](https://scorecard.dev/viewer/?uri=github.com/jhoblitt/pitmaster)

pitmaster tracks tasks in a git repository. A task's id, title, tags,
dependencies and acceptance criteria live in an append-only event log on a
branch of that same repository; its status is folded from the log rather than
stored anywhere. One binary, no server, no database.

Use it where "done" has to mean somebody accepted the work. A merge says code
landed, not that anyone judged it finished; a checklist in a file goes stale;
and a plan file that anything with a file write can edit is not a gate.

- **Status is recorded, never inferred from a merge.**
- **pitmaster is the only writer of its state.** Editing a file changes nothing
  it consults, and it refuses a log whose head commit it did not write.
- **The gates hold.** A task cannot start until every dependency is done, and
  cannot be accepted until every acceptance criterion is answered. Either gate
  can be overridden, and the override is recorded as its own act.
- **It does not run a criterion's command, and does not verify a result.**
  `exit: 0` is a value it stores, not a check it made. What judges evidence is
  a person reading it before closing.
- **It is not a security boundary.** A closer supplies its own evidence and
  names its own actor. The guarantee is a record of who said what.

## Install

```console
$ go install github.com/jhoblitt/pitmaster/cmd/pitmaster@latest
```

Release archives for linux amd64 and arm64 are on the
[releases page](https://github.com/jhoblitt/pitmaster/releases). From a clone,
`make build` links `bin/pitmaster`.

`git` must be on the path. `sync` and `reconcile` additionally need
[`gh`](https://cli.github.com/), authenticated against the forge they ask about.

## Usage

Every block below runs, in order, in a git repository with at least one commit,
and nothing else is assumed: the two sections that need a remote — publishing
the log, and reading it from a clone — create one with the commands they show.
Object ids are from one run and yours will differ, and `...` marks output cut
for length.

Each block is a step of one walkthrough rather than an example on its own, so
the board grows as you go and the last `status` in each section is the board at
that point, not at the end.

Every event records who wrote it, so name an actor once:

```console
$ export PITMASTER_ACTOR=dana
```

Create the branch the log lives on — the only command that creates it:

```console
$ pitmaster init
created the log on pitmaster-state, at 3552dca56e00c61093933fd80e25152d3e8d0681
```

Two tasks, the second waiting on the first:

```console
$ pitmaster add db-schema "the events table gets a version column" --tag unit=store
added db-schema: the events table gets a version column

$ pitmaster add db-backfill "existing rows get a version" --tag unit=store
added db-backfill: existing rows get a version

$ pitmaster depend db-backfill --on db-schema
added 1 dependency to db-backfill: db-schema
```

Acceptance criteria say what finishing a task means: a name, its text, and
optionally the command that settles it.

```console
$ pitmaster criteria db-schema --name migration \
    --text "the migration adds the column and the store reads it" \
    --command "go test ./internal/store -run TestMigrate"
added 1 criterion to db-schema: migration

$ pitmaster criteria db-schema --name rollback --text "the migration is reversible"
added 1 criterion to db-schema: rollback

$ pitmaster criteria db-backfill --name backfilled \
    --text "every row has a version" \
    --command "go test ./internal/store -run TestBackfill"
added 1 criterion to db-backfill: backfilled
```

```console
$ pitmaster status
board  ░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░  0 of 2 accepted (0%), 0 merged and unaccepted, 0 in progress

  store  ░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░  0/2

  █ accepted   ▒ merged and unaccepted   ░ not merged

store
  ░ db-backfill  blocked      existing rows get a version             waits on db-schema
  ░ db-schema    ready        the events table gets a version column

```

`store` is the heading because the rows are grouped by the `unit` tag, which is
`--group-by`'s default; any tag key will do, and a task carrying none lands under
`(untagged)`. "Merged and unaccepted" is the `shipped` state: work whose pull
request merged with nobody having accepted it, which only `sync` records, from
the forge. Nothing in this walkthrough reaches it.

Starting the blocked one is refused, by name:

```console
$ pitmaster start db-backfill
pitmaster: the gate refused: the start gate refuses db-backfill: db-backfill waits on db-schema, which is ready (start:blocked:db-schema)
$ echo $?
1
```

Starting the other prints its brief:

```console
$ pitmaster start db-schema
started db-schema

db-schema  in_progress
  title     "the events table gets a version column"
  tags      unit="store"
  claimant  "dana"

criteria
  migration  "the migration adds the column and the store reads it"  [unanswered]
             $ "go test ./internal/store -run TestMigrate"
  rollback   "the migration is reversible"  [unanswered]

dependencies
  none

the start gate refuses
  db-schema is already being worked on by dana (start:claimed:dana)

the acceptance gate refuses
  nothing answers the criterion "migration" of db-schema: the migration adds the column and the st… (close:uncovered:migration)
  nothing answers the criterion "rollback" of db-schema: the migration is reversible (close:uncovered:rollback)
```

The gate lines are each gate's answer *now*, not a failure: a task you just
claimed is one the start gate would refuse a second claim on.

You run the command; pitmaster records what it said. A result names a
`criterion` the task declares and carries a `data` map that must say something;
everything else is optional, and pitmaster reads nothing inside `data`. `tree`
names the tree the run happened against: spelled in full, and checked to resolve
in this repository, which is what makes the answer checkable later. A result is
recorded against work somebody is doing, so `record` refuses a task nobody has
started.

The file is written by hand or by whatever ran the command. pitmaster does not
run it, and has no helper that does.

```console
$ cat > migration.yaml <<YAML
results:
  - criterion: migration
    tree: $(git rev-parse "HEAD^{tree}")
    data:
      exit: 0
      tail: |
        ok  example.com/app/internal/store  0.42s
YAML

$ pitmaster record db-schema -f migration.yaml
recorded 1 result for db-schema: migration
```

`show` says which criteria have been answered and the tree each answer named, so
you can check that tree out and run the command again. It does not print the
`data` itself: that is unbounded, pitmaster never interprets it, and only the
latest answer per criterion would be there to print — the series of answers is
the log's account and not this verb's. What you read here is what is still
unanswered before you accept anything.

```console
$ pitmaster show db-schema
id: db-schema
title: the events table gets a version column
state: in_progress
tags:
  unit: store
criteria:
  - name: migration
    text: the migration adds the column and the store reads it
    command: go test ./internal/store -run TestMigrate
    answered: true
    tree: 853694aae8816094a0d875fee7ea26278dbf5d0f
  - name: rollback
    text: the migration is reversible
    answered: false
claimant: dana
defined: true
```

`defined: true` says an `add` brought this id into being. The log can hold
events about an id nothing ever added — a dependency naming one, say — and such
a task reads `defined: false`.

One criterion is still unanswered, so the acceptance gate refuses:

```console
$ pitmaster close db-schema
pitmaster: the gate refused: the acceptance gate refuses db-schema: nothing answers the criterion "rollback" of db-schema: the migration is reversible (close:uncovered:rollback)
$ echo $?
1
```

`--attest` answers a criterion no command settles, and `close` accepts:

```console
$ pitmaster close db-schema --attest "rollback=reverted on a copy of staging, the column came back"
accepted db-schema, recording 1 result: rollback
```

The dependent task is now startable:

```console
$ pitmaster start db-backfill
started db-backfill

db-backfill  in_progress
  title     "existing rows get a version"
  tags      unit="store"
  claimant  "dana"

criteria
  backfilled  "every row has a version"  [unanswered]
              $ "go test ./internal/store -run TestBackfill"

dependencies
  db-schema  done

the start gate refuses
  db-backfill is already being worked on by dana (start:claimed:dana)

the acceptance gate refuses
  nothing answers the criterion "backfilled" of db-backfill: every row has a version (close:uncovered:backfilled)
```

`close -f` records the remaining results and accepts in one act:

```console
$ cat > backfill.yaml <<YAML
results:
  - criterion: backfilled
    tree: $(git rev-parse "HEAD^{tree}")
    data:
      exit: 0
      tail: |
        ok  example.com/app/internal/store  1.10s
YAML

$ pitmaster close db-backfill -f backfill.yaml
accepted db-backfill, recording 1 result: backfilled

$ pitmaster status
board  ████████████████████████████████████████  2 of 2 accepted (100%), 0 merged and unaccepted, 0 in progress

  store  ██████████████████████████████  2/2

  █ accepted   ▒ merged and unaccepted   ░ not merged

store
  █ db-backfill  done         existing rows get a version
  █ db-schema    done         the events table gets a version column

```

### Publishing the board

`push` publishes the log branch to the repository's `origin`, so that others
read the same board. It is the one verb here that needs a remote: a repository
with none is nothing to publish to, and `push` fails saying so. A real project
already has its `origin`; this walkthrough makes one, which is also what the
next section clones.

```console
$ git init -q --bare ../board-remote.git
$ git remote add origin ../board-remote.git

$ pitmaster push
refs/heads/pitmaster-state
  local   74fbaef35746eead77e48c9246b194171b59e968
  remote  74fbaef35746eead77e48c9246b194171b59e968
```

### Reading the board from a clone

This section runs in a *clone* of that repository, not in it. `git clone` leaves
the log branch as a remote ref, so a clone has no board and `status` says so —
and its advice to `init` is wrong here: that starts a second log, and `push`
then refuses to fast-forward the remote over it. Fetch the branch instead.

```console
$ git clone -q ../board-remote.git ../board-clone
$ cd ../board-clone

$ pitmaster status
pitmaster: the log does not exist: . holds no refs/heads/pitmaster-state: pitmaster init creates it
$ echo $?
3

$ git fetch origin pitmaster-state:pitmaster-state
...
 * [new branch]      pitmaster-state -> pitmaster-state

$ pitmaster status
board  ████████████████████████████████████████  2 of 2 accepted (100%), 0 merged and unaccepted, 0 in progress
...
```

The rest of the walkthrough is back in the first repository: `cd` out of the
clone before going on.

### Forty tasks at once

`add -f` reads one task, or a list under `tasks:`, each with its tags,
dependencies and criteria. An entry needs an `id`; `title`, `tags`,
`dependencies` and `criteria` are optional, a criterion needs a `name` and
`text` and may carry a `command`, and a key none of those names is refused
rather than ignored. A list is validated whole and written whole: a defect on
the three-hundredth entry leaves nothing written, and the refusal names the
entry.

```console
$ cat > tasks.yaml <<'YAML'
tasks:
  - id: api-errors
    title: the API returns a typed error body
    tags:
      unit: api
      area: server
    criteria:
      - name: shape
        text: every 4xx carries code, message and request id
        command: go test ./internal/api -run TestErrorBody
  - id: api-docs
    title: the error body is documented
    tags:
      unit: api
    dependencies: [api-errors]
    criteria:
      - name: documented
        text: docs/api.md lists every code
YAML

$ pitmaster add -f tasks.yaml
added 2 tasks: api-errors, api-docs
```

The file's content is recorded; its path is not. Editing it afterwards changes
nothing, and feeding it again is a duplicate rather than an update:

```console
$ pitmaster add -f tasks.yaml
pitmaster: adding the 2 tasks in tasks.yaml: the board will not take that: the board already holds api-errors, so adding api-errors would be a second task with one id: an update is depend, criteria or tag
$ echo $?
2
```

### The refusal you will meet first

A task with no acceptance criteria cannot be started, because nothing says what
finishing it would mean:

```console
$ pitmaster add typo "fix the typo in the banner"
added typo: fix the typo in the banner

$ pitmaster start typo
pitmaster: the gate refused: the start gate refuses typo: typo carries no acceptance criteria, so nobody has written down what finishing it means (start:incomplete)
$ echo $?
1
```

Write what finishing it means, and it starts:

```console
$ pitmaster criteria typo --name fixed --text "the banner spells it right"
added 1 criterion to typo: fixed

$ pitmaster start typo
started typo
...
```

Or, where writing one down is not worth it, override that refusal by name. The
`start` that follows is an ordinary one that finds it covered.

```console
$ pitmaster add rotate-key "rotate the signing key"
added rotate-key: rotate the signing key

$ pitmaster force rotate-key --overrides start:incomplete --reason "a one-liner with no test to write"
recorded the override of start:incomplete on rotate-key: a one-liner with no test to write

$ pitmaster start rotate-key
started rotate-key

rotate-key  in_progress
  title     "rotate the signing key"
  claimant  "dana"

criteria
  none: nothing says what finishing rotate-key means, so the start gate holds it

dependencies
  none

overrides that still stand
  start:incomplete

the start gate refuses
  rotate-key carries no acceptance criteria, so nobody has written down what finishing it means (start:incomplete)
  rotate-key is already being worked on by dana (start:claimed:dana)

the acceptance gate refuses
  rotate-key carries no acceptance criteria, so there is nothing for the evidence to answer (close:incomplete)
```

The brief is printed in full here because what it says next matters. The start
landed, and the start gate still reports `start:incomplete`: the gate lines are
each gate's answer *now*, and the override above them is what let the start
through. The override covers that one refusal and no other, so the acceptance
gate is already refusing `close:incomplete` — a task with no criteria has
nothing for the evidence to answer, and accepting it takes a second `force`
quoting that name. One override past the start gate is deliberately not a way
past the acceptance gate. On the board, a task whose state rests on an override
that still stands carries `!forced` beside it.

## Reference

`pitmaster --help` lists every verb, grouped by whether it is about one task or
about the board, and `pitmaster <verb> --help` is the reference for one: what it
writes, what it refuses, and the file it reads where it reads one. What follows
is what that output does not carry.

### The forge verbs

`sync`, `reconcile` and `check` tie merges to tasks, and ask GitHub through
`gh`. A pull request body may carry a `Task: <id>` trailer: `sync` turns the
merge of one into a shipment, which is the only way a task becomes `shipped`;
`reconcile` reports where the board and the forge disagree about the same work;
`check` judges one pull request. The trailer is an enrichment and never an
obligation — a body naming no task passes with nothing reported, and a task may
be completed with no pull request at all.

### States

A task's state is folded from the log; nothing stores it.

| State | |
|---|---|
| `draft` | defined, but nothing yet says what finishing it means |
| `blocked` | a dependency is not done |
| `ready` | its dependencies are done and nobody has claimed it |
| `in_progress` | somebody holds the claim |
| `shipped` | the work merged and nobody has accepted it; `sync` alone records this |
| `done` | accepted against its criteria, until a `retract` takes it back out |
| `unadded` | the board holds no such task |

`show` on an id the board does not hold is not an error: it prints `state:
unadded` with `defined: false` and exits `0`. `defined: false` says the log
mentions that id — a dependency names it, say — and no `add` ever defined it.

### Exit codes

They are contract.

| Code | Meaning |
|---|---|
| `0` | it did what it was asked |
| `1` | refused: a gate said no, a reconciliation found two records disagreeing, or a check failed a pull request |
| `2` | the call was malformed, or the board will not take what it states |
| `3` | pitmaster could not carry it out: no log on the branch, a commit on it pitmaster did not write, a ref that does not exist, git or gh failed |

A gate's refusal is `1` and an override may stand in for it. A call stating
something that is not so — a duplicate id, a cycle, a criterion the task does
not declare, a tree the repository does not hold — is `2`, which no override
covers. A caller that treats `1` and `3` alike will retry a refusal and give up
on an outage.

### Flags

`--repo` is the repository (default `.`), `--branch` the branch the log lives on
(default `pitmaster-state`), and `--actor` who the events record — required by
every verb that writes.

A flag is read from the command line, then from `PITMASTER_<FLAG>`, then from a
`--config` file holding flag values. `--on`, `--tag` and `--attest` are command
line only: the config reader cannot represent a repeated flag whose values may
contain a comma.

## The log

`pitmaster-state` is an orphan branch sharing no history with your own, so it
never appears in a diff or a merge. Its events are content-addressed and ordered
by their position in the log, never by a clock.

**Every commit pitmaster writes carries a `Pitmaster-Event` trailer, and it
refuses to operate on a log whose commits do not.** A write appends nothing and
`push` publishes nothing. `status` prints the board it could read, then the
refusal, and exits `3`, because somebody repairing a log by hand needs to see
what it holds:

```console
$ git worktree add ../log-branch pitmaster-state
$ git -C ../log-branch commit -q --allow-empty -m "tidy the log"
$ pitmaster status
the log on refs/heads/pitmaster-state in . is not whole: the log holds a commit pitmaster did not write: commit b87ac4102c01973af181a637a235d8a774d23678 on refs/heads/pitmaster-state: it carries no Pitmaster-Event trailer, and every commit pitmaster writes carries one
...
$ echo $?
3
```

No flag waives that, and `force` does not cover it: a force records its override
as an event, so it would have to append to the very head it was excusing. The
remedy, which the refusal spells out, is to reset the branch to the last commit
whose trailer is whole and then run the verb that records what the hand-made
commit was reaching for.

It catches the hand that did not mean it — a `git commit` on the branch, an
event file edited in a worktree, a revert, a cherry-pick. It catches nobody who
means it: the trailer is one line anybody can copy.

## For agents

- Set `PITMASTER_ACTOR` to something that identifies you. Every write is refused
  without it, and every event carries it.
- `start <id>` is how you get the task statement. Read the brief it prints: it
  carries the criteria you must answer and the refusals standing against you.
- **Editing a file to change a task is a defect, not a shortcut.** Nothing in the
  repository's files — plans, indexes, generated graphs — changes what pitmaster
  consults, and no commit you make on the log branch will be read as state. If a
  gate refuses, either do the work or record a `force` with a reason.
- Record each result when it happens, naming the tree it ran against, rather than
  assembling them at close time against trees that have since moved.
- Parse `status --output yaml` and `show <id>`, not the text renderings.
- `pitmaster <verb> --help` states what that verb refuses and why. Read it
  before deciding a refusal is a bug.
- In a fresh clone, fetch the log branch before reading the board. Running
  `init` there forks the log, and `push` will refuse to publish the fork.
- On exit `1` the tool refused you and retrying changes nothing; on `2` your call
  was wrong; only `3` is worth retrying, and only once what it names is fixed.

## Development

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/);
commitlint enforces this on every pull request. Every GitHub Action is pinned
to a commit SHA: run `pinact run` after editing a workflow and `actionlint`
before committing it. `make check` is the local gate, and `make tools` installs
the pinned linter. `hack/readme/verify.sh` runs every command this file states
and diffs every transcript against what it printed; run it after editing either.

`docs/design.md` is the canonical description of the tool and the reasoning
behind it.

## License

[Apache-2.0](LICENSE)
