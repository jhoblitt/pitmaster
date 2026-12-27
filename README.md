# pitmaster

[![ci](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml/badge.svg)](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/jhoblitt/pitmaster/badge)](https://scorecard.dev/viewer/?uri=github.com/jhoblitt/pitmaster)

pitmaster tracks tasks in a git repository. A task's id, title, tags,
dependencies, conflicts, priority and acceptance criteria live in an append-only
event log on a branch of that same repository; its status is folded from the log
rather than stored anywhere. One binary, no server, no database.

Use it where "done" has to mean somebody accepted the work. A merge says code
landed, not that anyone judged it finished; a checklist in a file goes stale;
and a plan file that anything with a file write can edit is not a gate.

- **Status is recorded, never inferred from a merge.**
- **pitmaster is the only writer of its state.** Editing a file changes nothing
  it consults, and it refuses a log whose head commit it did not write.
- **The gates hold.** A task cannot start until every dependency is done, nor
  while a task it conflicts with is in progress, and cannot be accepted until
  every acceptance criterion is answered. Either gate can be waived with
  `--force <why>`, and every refusal it waives is recorded as its own act in the
  log.
- **It says what to start next.** `next` lists the tasks that can be started
  now, the most urgent first, so nobody has to work it out from the board.
- **It does not run a criterion's command, and does not verify a result.**
  `exit: 0` is a value it stores, not a check it made. What judges evidence is
  a person reading it before closing, and `show` says which criteria a command
  could settle and which only somebody's judgment can — never that one ran.
- **It is not a security boundary.** A closer supplies its own evidence and
  names its own actor. The guarantee is a record of who said what.

An agent driving pitmaster through Claude Code has a plugin of its own,
[pitmaster-claude](https://github.com/jhoblitt/pitmaster-claude), whose skill
carries the rules this guide states plus the ones only an agent needs. The
binary and this guide stand on their own; the plugin is not required to use
either.

## Install

```console
$ go install github.com/jhoblitt/pitmaster/cmd/pitmaster@latest
```

`go install` puts the binary in `$(go env GOPATH)/bin`, which has to be on your
`PATH` for the commands below to be found. Release archives for linux amd64 and
arm64 are on the
[releases page](https://github.com/jhoblitt/pitmaster/releases). From a clone,
`make build` links `bin/pitmaster`.

`git` must be on the path. `sync` and `reconcile` additionally need
[`gh`](https://cli.github.com/), authenticated against the forge they ask about.

## Usage

Every block below runs, in order, starting in an empty directory, and nothing
else is assumed: the blocks make the repository, the tasks and the remote they
need. Every object id below is from one run and they agree with each other: the
commit ids will differ in yours, and the tree ids, which are content rather than
history, will not. `...` marks output cut for length. A harness in pitmaster's
own repository runs every command printed here, in this order, from an empty
directory, diffs the output of every `pitmaster` command against what that run
printed, and checks the exit code of every other command it states: what you see
below is what it said.

Each block is a step of one walkthrough rather than an example on its own, so
the board grows as you go and the last `status` in each section is the board at
that point, not at the end.

pitmaster tracks the tasks of a git repository, so the walkthrough starts by
making one. Any repository with at least one commit will do; this is the one the
rest of the guide runs in. The two `git config` lines are local to it and
override nothing global: pitmaster writes git commits, and git refuses to commit
without a name and an email.

```console
$ mkdir board-demo
$ cd board-demo
$ git init -q -b main .
$ git config user.name "dana"
$ git config user.email "dana@example.com"
$ echo "the repository pitmaster tracks" > README.md
$ git add README.md
$ git commit -q -m "the repository pitmaster tracks"
```

Every event records who wrote it, so name an actor once:

```console
$ export PITMASTER_ACTOR=dana
```

Create the branch the log lives on — the only command that creates it:

```console
$ pitmaster init
created the log on pitmaster-state, at 7e9a742a83eb47e5e240b5b494c664a69facbf87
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

`status` renders the board. On its own it prints the summary, which is
everything above the `store` heading here, and `--detail` adds the board itself
under it: a row for every task, beneath its group. The rows are asked for
because they are the part that grows with the board, and on one this small they
are the part worth reading.

```console
$ pitmaster status --detail
0 of 2 accepted (0%)
░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░
0 merged and unaccepted, 0 in progress, 1 ready, 1 blocked, 0 draft
origin  no origin is configured, so this board has never left this copy
sync    no shipment recorded

  store  0/2  ○×

  ○ ready   × blocked   1 cell = 1 task

store
  × db-backfill  blocked      existing rows get a version             waits on db-schema
  ○ db-schema    ready        the events table gets a version column

```

The `origin` and `sync` lines say **how fresh this board is**, and they are
on every board. A board is a branch, so the copy you are reading can be behind
another copy, ahead of it, or divergent from it, and nothing in the rows would
tell you which — which is how a board comes to be trusted exactly when it is
wrong. `origin` is where this copy stands against the remote; here there is no
remote yet, so the board has never left this directory. `sync` is the verb that
turns a merged pull request into a shipment, and nothing has shipped anything
here. Both lines are explained in full under "How fresh the board is", below.

`store` is the heading because the rows are grouped by the `unit` tag, which is
`--group-by`'s default; any tag key will do, and a task carrying none lands under
`(untagged)`. `--tag unit=store` narrows the board to the tasks carrying that
tag, counts and all, and `--group` names which groups are rendered and in what
order, so a group nothing carries the tag for yet still gets a row.

The first three lines are the whole board at a glance: how much of the work
is accepted, that count as a bar, and where everything not yet accepted stands.
The bar measures one thing, acceptance, which is why a task nobody has accepted
leaves it empty whatever else is true of that task.

Each group then gets a row, and a row is a cell for every task in the group,
drawn with the mark of the task's state: `○` here for the task that is ready
and `×` for the one that is blocked. The legend under the rows names the marks
the board draws. A row is given sixty cells, and once any group holds more
tasks than that every group is drawn at one coarser scale, a whole number of
tasks to the cell, which the legend states; a state with a task in it keeps a
cell at any scale. "Merged and unaccepted" in the third line and `shipped` in
the legend are one state: work whose pull request merged with nobody having
accepted it, which only `sync` records, from the forge. Nothing in this
walkthrough reaches it.

Written to a terminal, the marks are in color: green for accepted, magenta for
shipped, yellow for in progress, blue for ready, red for blocked, and a faint
draft. Written anywhere else they are not, so a board piped to a file or pasted
into an issue is the text shown here, and it says as much: a color repeats its
mark and adds nothing to it. `--color always` and `--color never` say which
outright, `PITMASTER_COLOR` says it once for every call, and `NO_COLOR` is
honored.

The last column of a row is what that row's state turns on, and it is there only
where it explains something: the claimant of a task in progress, what a blocked
task waits on, that a shipped one is merged and unaccepted, `!forced` where the
state rests on an override. A `done` row carries none, and that is deliberate —
the claim is no longer what holds the task, and who accepted it, with the
evidence and the reason, is in `history`. There are no flags that filter the
board by state or by claimant: `--output yaml` carries both fields on every
task, and a caller selects on them.

`status` is for seeing where the work stands. What to start is a question of its
own, and `next` answers it:

```console
$ pitmaster next
db-schema  0  the events table gets a version column

origin  no origin is configured, so this board has never left this copy
sync    no shipment recorded
```

The first line is the task to start first. The number is its priority, which
nobody has set here; "What to start next", below, is where one matters.

Starting the blocked one is refused, by name:

```console
$ pitmaster start db-backfill
pitmaster: the gate refused: the start gate refuses db-backfill: db-backfill waits on db-schema, which is ready (blocked:db-schema)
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
  migration  "the migration adds the column and the store reads it"  [command, unanswered]
             $ "go test ./internal/store -run TestMigrate"
  rollback   "the migration is reversible"  [judgment, unanswered]
  pitmaster ran no command: an answer is whatever was recorded, and history db-schema prints it

dependencies
  none

the start gate refuses
  db-schema is already being worked on by dana (claimed:dana)

the acceptance gate refuses
  nothing answers the criterion "migration" of db-schema: the migration adds the column and the st… (uncovered:migration)
  nothing answers the criterion "rollback" of db-schema: the migration is reversible (uncovered:rollback)
```

The gate lines are each gate's answer *now*, not a failure: a task you just
claimed is one the start gate would refuse a second claim on. A `…` at the end
of one is a criterion's text cut where a message stops being readable on a
screen; the text whole is under `criteria` above it, and in `show`. Nothing in
the block above the gate lines is cut: a criterion's text and the command under
it print in full however long they are, so the `$` line is a line to copy and
run.

**A criterion's bracket says two things, and they are independent.** The first
is what kind of obligation it is: `command` where the definition names one,
printed under it on the `$` line, and `judgment` where it names none — which
nothing but somebody's word can ever settle. The second is what the log says
about it. The line under the block is why they are separate: pitmaster runs no
command and reads nothing inside a result, so a `command` criterion reading
`answered` says that something was recorded against it and **not** that anybody
ran it. Reading what was recorded is `history <id>`, and that is the reading to
judge an answer by.

You run the command; pitmaster records what it said. A result names a
`criterion` the task declares and carries a `data` map that must say something;
everything else is optional, and pitmaster reads nothing inside `data`. `tree`
names the tree the run happened against: optional, because a task with no code
has no tree and demanding one would mean an empty field or a lie, and where it
is given, spelled in full and checked to resolve in this repository, which is
what makes the answer checkable later. A result is
recorded against work somebody is doing, so `record` refuses a task nobody has
started. A criterion that already has an answer may be answered again, and the
new result supersedes the old: nothing is overwritten, and both stay in the log.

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

`show` says what kind of obligation each criterion is, which of them have been
answered, and the tree each answer named, so you can check that tree out and run
the command again. It does not print the `data` itself: that is unbounded,
pitmaster never interprets it, and only the latest answer per criterion would be
there to print — the series of answers is the log's account and not this verb's.
What you read here is what is still unanswered before you accept anything, and
which answers nothing but somebody's judgment could have produced.

`obligation` is the brief's two words as a key a program reads: `command` where
the criterion names one and `judgment` where it names none. It comes from the
definition, so an answer never moves it — and it is **not** a report that the
command ran, which is not something pitmaster can be asked. Whatever a run would
have said is inside `data`, which nothing here interprets and this verb does not
emit.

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
    obligation: command
    answered: true
    tree: 9072be7e64cfc31a215fc61a21d0cb42715bc54c
  - name: rollback
    text: the migration is reversible
    obligation: judgment
    answered: false
claimant: dana
defined: true
```

`answered: true` says that the acceptance gate has an answer it would take.
A `retract` turns it back to `false` until somebody answers again; see
"Reading a task, and acting on what it says".

`defined: true` says an `add` brought this id into being. The log can hold
events about an id nothing ever added — a dependency naming one, say — and such
a task reads `defined: false`. `merged: true` is there once the task's work has
merged, whatever its state is since, and `acceptance_withdrawn`, with the
`actor` and the `reason`, from a `retract` until the task is accepted again.

One criterion is still unanswered, so the acceptance gate refuses:

```console
$ pitmaster close db-schema
pitmaster: the gate refused: the acceptance gate refuses db-schema: nothing answers the criterion "rollback" of db-schema: the migration is reversible (uncovered:rollback)
$ echo $?
1
```

`--attest` answers a criterion no command settles: it records a result whose
`data` is the sentence itself, under the key `attest`, which is what `history`
prints below. It is repeatable, one `<criterion>=<text>` per criterion, and
`record` takes it too. Here it covers the last one, and `close` accepts.
Pointed at a criterion a command could settle, it answers that too and warns —
"Attesting what a command could have settled", below.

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
  backfilled  "every row has a version"  [command, unanswered]
              $ "go test ./internal/store -run TestBackfill"
  pitmaster ran no command: an answer is whatever was recorded, and history db-backfill prints it

dependencies
  db-schema  done

the start gate refuses
  db-backfill is already being worked on by dana (claimed:dana)

the acceptance gate refuses
  nothing answers the criterion "backfilled" of db-backfill: every row has a version (uncovered:backfilled)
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
2 of 2 accepted (100%)
████████████████████████████████████████████████████████████
0 merged and unaccepted, 0 in progress, 0 ready, 0 blocked, 0 draft
origin  no origin is configured, so this board has never left this copy
sync    no shipment recorded

  store  2/2  ██

  █ accepted   1 cell = 1 task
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
  local   dd18744862e8d927d155ee88d30c3dff593919ca
  remote  dd18744862e8d927d155ee88d30c3dff593919ca
```

The board's `origin` line now reads differently: this copy has published, so
what it holds and what it last heard origin holds are the same commit.

```console
$ pitmaster status
2 of 2 accepted (100%)
████████████████████████████████████████████████████████████
0 merged and unaccepted, 0 in progress, 0 ready, 0 blocked, 0 draft
origin  in step, as this copy last heard
sync    no shipment recorded
...
```

### Reading the board from a clone

This section runs in a *clone* of that repository, not in it. `git clone` leaves
the log branch as a remote ref, so a clone has no board until `pull` takes it,
and `status` says so. `init` is not the verb here and refuses: a second log
would share no commit with the published one, and `push` could never publish it.

`git clone` warns here, and leaves a working tree with no files in it. That is
this walkthrough's remote and not a failure: the block above made it empty and
`pitmaster push` published the log branch alone, so its `HEAD` still names a
default branch nothing ever pushed and there is nothing to check out. A real
project's `origin` already carries its code and clones normally. Either way the
board is not in the working tree, and every command below reads it the same.

```console
$ git clone -q ../board-remote.git ../board-clone
warning: remote HEAD refers to nonexistent ref, unable to checkout
$ cd ../board-clone

$ pitmaster status
pitmaster: the log does not exist: . holds no refs/heads/pitmaster-state, and origin publishes it, as this copy last heard: pitmaster pull takes it
$ echo $?
3

$ pitmaster init
pitmaster: creating the log on pitmaster-state: origin already publishes the log: this copy last heard refs/heads/pitmaster-state there at dd18744862e8d927d155ee88d30c3dff593919ca, and a log created here would share no commit with it: pitmaster pull takes the published one
$ echo $?
1

$ pitmaster pull
took pitmaster-state from the remote, at dd18744862e8d927d155ee88d30c3dff593919ca

$ pitmaster status
2 of 2 accepted (100%)
████████████████████████████████████████████████████████████
0 merged and unaccepted, 0 in progress, 0 ready, 0 blocked, 0 draft
...
```

`pull` is `push` on the other side, and it takes the branch rather than merging
it: a copy that has appended events of its own is not behind the remote but
divergent, and taking either tip would drop the other's events, so it says so
and moves nothing. Nothing merges two logs and no verb does, so a divergence is
put right by hand. Read what the remote holds and what this copy holds that it
does not:

```
git fetch origin pitmaster-state
git log --oneline FETCH_HEAD..pitmaster-state   # the events only this copy holds
git branch remote-board FETCH_HEAD              # a branch, because --branch takes one
pitmaster history --branch remote-board         # the remote's board, read-only
```

Then take the remote's tip — `git update-ref refs/heads/pitmaster-state
FETCH_HEAD`, or delete the branch and `pitmaster pull` — and run the verbs that
record those acts again, against the board as it now reads. They are verbs and
not commits for the reason everything here is: a start recorded a second time is
a decision somebody is making again, and it may no longer be the right one.

`push` and `pull` both speak to `origin`, and there is no flag that names
another: a repository pitmaster tracks has one remote.

Run again with nothing new to take, `pull` writes nothing:

```console
$ pitmaster pull
pitmaster-state is already what the remote holds, at dd18744862e8d927d155ee88d30c3dff593919ca
```

The rest of the walkthrough is back in the first repository, so go back to it
before running anything else — every block below is read as running there:

```console
$ cd ../board-demo
```

### How fresh the board is

Those two lines under the headline are the whole of what a board cannot say by
being read. Only `push` publishes and only `pull` takes, so the copy in front of
you can be behind another copy, ahead of it, or divergent from it, and the rows
look identical in all four cases. The lines say which.

**`origin` costs no network, and says what it is.** It is read from the
remote-tracking ref — the copy of `origin/pitmaster-state` that `git` moves on
every fetch and on every successful push — so it reports what this copy **last
heard** origin held, not what origin holds now. Every line of it that makes a
claim about origin's content says so in those words, because a freshness report
that is itself silently stale is worse than none. Reading the live tip would
take a fetch on the verb you run most, which would make the board need a network
and a credential to print, and no verb that reads state does. `pitmaster pull`
is what makes the answer current; `push` is what makes this copy's events
origin's. These lines, and nothing else:

| `origin` says | what it means |
|---|---|
| `no origin is configured, so this board has never left this copy` | the repository has no `origin`, so there is nothing to publish to |
| `nothing heard from origin: push publishes this copy's board, pull takes origin's` | there is an `origin`, and this copy has never fetched from it or pushed to it on this branch |
| `in step, as this copy last heard` | this copy holds exactly what it last heard origin held |
| `as this copy last heard, 2 events unpublished: push publishes them` | this copy holds events origin did not — only `push` sends them |
| `as this copy last heard, 1 event untaken: pull takes them` | origin held events this copy does not |
| `as this copy last heard, diverged: 2 unpublished and 3 untaken, and nothing merges two logs` | both at once, which is two writers; the section above is how it is put right |
| `as this copy last heard, diverged: this copy and origin share no commit, so this is a second board and nothing merges two logs` | the fork an `init` makes in a clone that had not yet heard of origin's board, before either copy has been written to |

The counts are of events, not of commits: the branch's first commit appends no
event. **A commit nobody's `pitmaster` wrote is counted as an event, and the two
sides of the count are not alike about it.** On this copy's side the board is
printed with the refusal that names the commit, and the call exits `3`, because
reading the board reads this copy's branch. On origin's side nothing has read it
— a read never walks the remote-tracking ref — so such a commit is counted as an
untaken event, the board exits `0`, and the line says `pull takes them`. It
does: `pull` is fast-forward only and takes what it is given, and the *next*
`status` is what refuses it and names the commit to undo. So a `pull` that
leaves the board refusing is not a surprise about `pull`, and the section above
is the remedy.

The answer itself — in step, ahead, behind or diverged — never comes from those
counts, which is why the fork above reads as a fork: two logs that share no
commit hold none of each other's, and the counts alone would read as a copy that
is merely behind.

Both the counts and the position below are what the *read* produced: on a board
whose log is not whole the refused object is gone from the events while its
commit stays on the branch, so the count is of what could be read. The refusal
beside the board is what says that is what you are looking at.

**`sync` is a position in the log, and never an age.** The verb runs on a timer
or on a merge notification, and how long ago it last ran is not something the
log can be asked: an event carries no clock, and a `sync` that found nothing new
wrote nothing at all, so even the position of sync's last write is not the
position of its last run. What the log does hold is the shipments themselves —
`shipped` is the one kind `sync` writes, and the only kind anything writes — so
the line says how many there are and where the last of them sits:
`3 shipments, the last at event 19 of 23`, or `no shipment recorded`. To date
one, read the commit that appended it: `git log pitmaster-state`.

Narrowing the board with `--tag` does not narrow either line. They are about the
log and the branch, not about any task on them.

### Forty tasks at once

`add -f` reads one task, or a list under `tasks:`, each with its tags,
dependencies, conflicts, priority and criteria. An entry needs an `id` and a
`title`; `tags`, `dependencies`, `conflicts`, `priority` and `criteria` are
optional, a criterion needs a `name` and `text` and may carry a `command`, and a
key none of those names is refused rather than ignored, as is one stated twice.
A file is validated whole and written whole: a defect on the three-hundredth
entry leaves nothing written, and the refusal names the entry. A single task is
the same keys at the top of the file with no `tasks:` over them — `id: V33`,
`title: the verdict function`, and so on — which is the shape `show --spec`
writes.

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

The order of the file does not matter. A dependency or a conflict names any task
the board holds or the file states, above it or below, and a conflict stated on
both of its tasks is one conflict. Dependencies that close a loop inside the
file are refused, naming the loop.

A file may also be several YAML documents separated by `---`, each of them one
task or a `tasks:` list, and all of them are one load. An empty document is
nothing. So the tasks of one board go onto another as they are, and an id that
is not on the first stops the copy before anything is written:

```sh
(for id in api-errors api-docs; do
	pitmaster show "$id" --spec || exit
	echo ---
done) > specs.yaml && pitmaster --repo ../other-repo add -f specs.yaml
```

The file's content is recorded; its path is not. Editing it afterwards changes
nothing, and feeding it again is a duplicate rather than an update. The same
goes for the results files above: every one of them is scratch, read once and
never again, so keep them or delete them as you like — nothing in the board
points at them.

```console
$ pitmaster add -f tasks.yaml
pitmaster: adding task 1 of tasks.yaml: the board will not take that: the board already holds api-errors, so adding api-errors would be a second task with one id: an update is depend, conflict, criteria or tag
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
pitmaster: the gate refused: the start gate refuses typo: typo carries no acceptance criteria, so nobody has written down what finishing it means (incomplete)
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

Or, where writing one down is not worth it, waive the refusal with `--force` and
a reason. The reason is the flag's value, so a force always carries one.

```console
$ pitmaster add rotate-key "rotate the signing key"
added rotate-key: rotate the signing key

$ pitmaster start rotate-key --force "a one-liner with no test to write"
recorded 1 override on rotate-key (incomplete): a one-liner with no test to write
started rotate-key

rotate-key  in_progress
  title     "rotate the signing key"
  claimant  "dana"

criteria
  none: nothing says what finishing rotate-key means, so the start gate holds it

dependencies
  none

overrides that still stand
  incomplete  asked again at every gate

the start gate refuses
  rotate-key carries no acceptance criteria, so nobody has written down what finishing it means (incomplete)
  rotate-key is already being worked on by dana (claimed:dana)

the acceptance gate refuses
  rotate-key carries no acceptance criteria, so there is nothing for the evidence to answer (incomplete)
```

The brief is printed in full here because what it says next matters. The start
landed, and both gates still report `incomplete`: the gate lines are each gate's
answer *now*, and `overrides that still stand` above them is the exceptions
whose condition still holds. Each one says how far it reaches, and that is the
line to read — `asked again at every gate` means the acceptance gate is going to
ask this again, whatever the override above it says:

```console
$ pitmaster close rotate-key
pitmaster: the gate refused: the acceptance gate refuses rotate-key: rotate-key carries no acceptance criteria, so there is nothing for the evidence to answer (incomplete)
$ echo $?
1
```

**A waiver carries when it settled something about the work, and is asked again
when it settled something about the moment one act was made in.** `incomplete`
is the second: the criteria were not written yet when you began, and the
expectation between the start and the close is that you wrote them — which is
the close gate's whole job to check. Waiving "I may begin before anybody wrote
that down" is not waiving "accept this with nothing defining acceptance", so
accepting `rotate-key` takes its own `close --force <why>`, recorded with its
own reason. A dependency is the other case: forcing past one settles that this
work goes ahead without it, which is as true at the close as at the start, so an
override of it carries — which the next section shows. The task carries
`!forced` on the board either way, for ever.

### Reading a task, and acting on what it says

`show --output text` prints the brief for any task, started or not. It is where
the refusal names come from: you do not have to trigger a refusal to learn what
it is called.

```console
$ pitmaster show typo --output text
typo  in_progress
  title     "fix the typo in the banner"
  claimant  "dana"

criteria
  fixed  "the banner spells it right"  [judgment, unanswered]

dependencies
  none

the start gate refuses
  typo is already being worked on by dana (claimed:dana)

the acceptance gate refuses
  nothing answers the criterion "fixed" of typo: the banner spells it right (uncovered:fixed)
```

Read it as the answer to four questions. What finishing it means is under
`criteria`, each criterion carrying what could settle it and what has —
`[judgment, unanswered]` here, this one naming no command and nothing having
answered it. What it waits for is under `dependencies`. Who holds it is
`claimant`. And each gate's answer *right now* is at the bottom, every refusal
with the name in parentheses that an override records it under — `pitmaster
close typo --force <why>` waives every one of them that is still standing when
it runs. A task you just started always refuses a second start, so a gate line is
not a fault to fix.

A refusal's name is `<kind>`, and `<kind>:<subject>` where the kind alone would
not say which one it is about. The subject, where there is one, is the
dependency, the conflicting task, the claimant or the criterion. So `incomplete`
is about the whole task and `uncovered:fixed` is about one criterion of it, and
an override of the second says nothing about any other criterion.

**The name is the fact, not the verb that met it.** Whether a dependency is done,
whether anybody wrote down what finishing a task means, and whether anybody is
working on it are each one condition asked at more than one moment, so each has
one name. The names used to begin with the verb — `start:blocked:D-1` beside
`close:blocked:D-1` — which made one judgment take two exceptions to record.

**Whether an override of a name reaches a later act is a separate question**,
and it turns on what was settled: **a waiver carries when it settled something
about the work, and is asked again when it settled something about the moment
one act was made in.** Forcing past a dependency settles that this work goes
ahead without that task, and the acceptance is of the same work, so `blocked`
and `undeclared` carry. Every other fact is how things stood when somebody acted
— who was working on what, how far the task had got — which has moved by the
next act, so each act that meets one carries its own `--force`. Every reading
that lists an override says which it is.

The kind is what it refused on, and there are eleven. The `--force` column is
the kind's own answer to whether an override may waive it at all, which is a
different question from whether a waiver of it carries:

| Kind | `--force` | |
|---|---|---|
| `incomplete` | waives it | the task carries no acceptance criteria. Both gates ask it and an override does **not** carry: waiving "I may begin before anybody wrote that down" is not waiving "accept this with nothing defining acceptance". |
| `blocked` | waives it | one dependency is not done, named as the subject. One refusal per dependency, so a force past one does not cover the next. Both gates ask it, and an override **carries** to the later one. |
| `conflict` | waives it | one task this one conflicts with is in progress, named as the subject. `start` alone, and there is one per task; the start of work that has merged is not asked it. An override covers that start and no later one: the two may overlap this once, and whoever takes the task over decides for themselves. See "Two tasks that change the same code". |
| `undeclared` | waives it | one dependency names a task the board does not hold, named as the subject. It is a kind of its own because the two call for different work: a `blocked` edge is waited for, and this one is a line to correct — it can never open, so reporting it as `blocked:BC-99` sent its reader to look up a task that does not exist. |
| `violated` | waives it | `depend` and `conflict` alone: what is being declared is broken the moment it exists. For a dependency, this task has already begun and the task it would wait on is not done; for a conflict, both are in progress. The other task is the subject. It is not `blocked` or `conflict`, and that is the point — see "Changing a task". |
| `claimed` | waives it | somebody holds the claim, named as the subject. `start` alone, and an override of one claim is not an override of that actor's next one. |
| `unclaimed` | waives it | nobody is working on the task, so there is nothing to record a result against or to accept. `record` and `close` both ask it, and an override does not carry: accepting work nobody did is its own judgment. |
| `uncovered` | waives it | one acceptance criterion has no answer, or none since the task was last retracted, named as the subject. `close` alone, and an override does not carry to a close made after a `retract`. |
| `unadded` | **never** | the board holds no such task, so there is no judgment to take an exception to. No override reaches it: a `--force` that would waive it is refused, and the way past is `add` — the one act that makes a task exist. |
| `accepted` | **never** | the task is already done, so there is nothing to start, to record a result against or to accept. `start`, `record` and `close` all ask it. The way past is `retract`, which withdraws the acceptance; before that each of them writes nothing, whatever flag is on it. |
| `removed` | **never** | somebody took the task off the board, so nobody is going to do it and there is nothing to start, to record a result against or to accept. `start`, `record` and `close` all ask it. The way past is `restore`, which puts it back. |

`undeclared` and `unadded` are both reachable only through a log written by
something other than these verbs, or by asking about an id that was never added:
`depend` refuses an edge to a task the board does not hold, and so does every
verb that acts on one. So `start <id>` on an id nobody added is the gate's
`unadded`, while `close <id>` and `record <id>` on one are a malformed call and
exit `2` before a gate is asked — for those two it is a refusal `show` reports
and nothing reaches. `undeclared` is forceable and lapses like every other
refusal; `unadded` is not, so `start <id> --force <why>` on an id
nobody added is refused exactly as the start without the flag was, exit `1`, and
the board stays as it was:

```console
$ pitmaster start ghost --force "it exists somewhere else"
pitmaster: the gate refused: the start gate refuses ghost: the board holds no task ghost, so there is nothing to start (unadded), and no --force waives it: the way past is add, which is the one act that makes a task exist; ghost carries no acceptance criteria, so nobody has written down what finishing it means (incomplete)
```

The gate reports its whole answer, because the answer did not change: what the
flag altered is nothing, and the note on the line is what says so. Before this
the force succeeded, and the board carried a row for a task nobody had added —
claimed, counted in the totals, with no title — which a later `add` of the same
id folded to a draft without ever clearing its `!forced` mark.

**An override lapses on its own**, once the gate stops raising the refusal it
names. There is no verb that revokes one and none is needed: write the criteria
a forced `incomplete` stood in for, and the refusal and the override go
together. Until then the task carries `!forced` on the board, and it carries it
afterwards too — lapsing is a report, not a revocation. What it reports is
whether the *condition* still holds, which is not the same as whether the
override still waives anything; `overrides that still stand` says both, a row at
a time. Nothing is ever removed from the log, so `history` still shows the
override and its reason. An override of `conflict` or `claimed` was of one
start, so it lapsed as that start landed and is never listed as standing.

**A `--force` on a verb that was refused nothing is an error**, exit `2`. There
would be nothing to override, and a flag that recorded nothing while the act
succeeded would read as an override the log holds. Run the verb, read what it
refuses, and run it again with `--force <why>`.

**A `--force` that would waive `unadded`, `accepted` or `removed` is refused**,
exit `1`, and it refuses the act whole: a force that may not record one of its
exceptions records none of them, so a refusal the flag could have waived is left
standing beside the one it could not. That is a refusal and not a usage error
because the board's answer about the task is the one it gave before the flag was
typed.

**`--force` is read from the command line and nowhere else** — not from
`PITMASTER_FORCE`, not from a `--config` file, unlike every other flag. An
environment variable that waived every gate in front of every later command,
with nothing on any command line saying so, is the escape hatch becoming the
route.

**Handing a task over** is two acts and no override. `stop` gives the claim up —
a dead agent is not a reason to force — and anybody can start it after that:

```console
$ pitmaster stop typo --reason "the banner is being rewritten instead"
typo is back in the queue: the banner is being rewritten instead

$ pitmaster start typo --actor sam
started typo
...
```

A task whose work has merged does not go back in the queue. `stop` leaves it
`shipped`, to be accepted or reworked by whoever takes it up next, and says so.

**Reopening an accepted task** is `retract`, which withdraws the judgment and
nothing else. It does not cascade: whatever had already started on the strength
of that judgment is reported and left exactly as it is, because unwinding other
people's work is a decision for a person. It is the only way back in: a `start`,
a `record` or a `close` of a task that is already done is refused, with or
without `--force`.

```console
$ pitmaster close db-schema --force "the rollback was checked again"
pitmaster: the gate refused: the acceptance gate refuses db-schema: db-schema is already accepted, so there is nothing to accept (accepted), and no --force waives it: the way past is retract, which is what withdraws an acceptance
$ echo $?
1

$ pitmaster retract db-schema --reason "the migration was reversible only on an empty table"
withdrew the judgment on db-schema: the migration was reversible only on an empty table
these had already started on it, and nothing was done to them:
  db-backfill  done  dana
```

`db-schema` is back where it was before the acceptance — in progress, claimed by
the same actor — so the work can be put right and closed again. The name beside
each dependent is its **claimant**, not whoever closed it: the fold keeps the
claim of a task that has since been accepted, and the claimant is who to ask
about work that may now have to be redone. Who accepted it, and why, is in that
task's `history`.

**Nothing recorded before a `retract` counts for the next acceptance.** The
judgment made on those answers was withdrawn, so `close` asks for every
criterion again, the ones the reason does not touch included:

```console
$ pitmaster close db-schema
pitmaster: the gate refused: the acceptance gate refuses db-schema: no answer to the criterion "migration" of db-schema since the retraction: the migration adds the… (uncovered:migration); no answer to the criterion "rollback" of db-schema since the retraction: the migration is revers… (uncovered:rollback)
```

Look again at what each one asks and `record` what you find, or answer it on the
`close`. Until then `show` says `answered: false` of it, and the brief says
`unanswered: its last answer is from before the retraction`. The old answers
stay in `history`, and a second `retract` asks for all of them once more. A
`--force` waives this `uncovered` like any other and leaves the same mark.

Until every copy of the board runs a pitmaster with this rule, an older one still
takes a bare `close` after a `retract`, and every copy then reads that task as
accepted and its old answers as `answered: true`.

Until the task is accepted again, `show` and the brief say who withdrew the
acceptance and why, so whoever takes it up next reads what was wrong with it.
Where the work has merged, `stop` and `reconcile` say it too.

**What happened, and who did it,** is `history`. The board and `show` report
where a task stands, which is what a gate decides against; this reports the
events themselves, so an answer that was superseded is still in it, and every
act carries the actor and the reason. It is also the only verb that prints a
result's `data`:

```console
$ pitmaster history db-schema
db-schema  7 events
  added         dana  "the events table gets a version column"  unit="store"
  criteria_set  dana  migration
  criteria_set  dana  migration, rollback
  started       dana
  recorded      dana
    migration  against 9072be7e64cfc31a215fc61a21d0cb42715bc54c
      exit: 0
      tail: |
        ok  example.com/app/internal/store  0.42s
  closed        dana
    rollback
      attest: reverted on a copy of staging, the column came back
  retracted     dana  "the migration was reversible only on an empty table"
```

`criteria_set` is the whole list as it stood after the act, never the one
criterion that act named, which is why two `criteria --name` calls read
cumulatively above: a criteria event states the list and not a change to it.

With no id it reports every task's events in one list, each line naming the
task. There are no times in it: the log is ordered by position and carries no
clock, so two copies of a board agree about order without agreeing about a
clock. Each entry's event id, which `--output yaml` carries, is the trailer of
the commit that appended it, so `git log pitmaster-state` is what dates one.

### Changing a task

A task is defined by events like any other fact about it, so changing one is a
verb rather than an edit. Feeding `add -f` again is a duplicate id, and the
refusal says which verbs do the job: `depend`, `conflict`, `criteria` or `tag`.
`prioritize` is one more, under "What to start next".

```console
$ pitmaster tag db-schema area=store --reason "it is the store unit's after all"
set 1 tag on db-schema: area=store

$ pitmaster untag db-schema area --reason "it is not"
removed 1 tag from db-schema: area
```

`criteria -f` states the whole list, which is how one is rewritten, and how one
is removed: state the list without it. `criteria --name` adds one to the list as
it stands, and that is the form that refuses a name the task already carries —
a result is filed under a criterion's name, and two `--name` calls that each
reset one would make the list depend on the order they ran in. A list may not be
emptied: a task with no criteria cannot be started, so say what finishing it
means instead.

```console
$ cat > criteria.yaml <<'YAML'
criteria:
  - name: migration
    text: the migration adds the column, the store reads it, and it reverses on a full table
    command: go test ./internal/store -run TestMigrate
  - name: rollback
    text: the migration is reversible on a table with rows in it
YAML

$ pitmaster criteria db-schema -f criteria.yaml
set 2 criteria on db-schema: migration, rollback
```

Criteria may not be rewritten under an acceptance that was made against them;
`retract` first, as above. Dependencies come and go the same way, and `--reason`
is optional on all of them — but an edge declared onto work that has already
begun has a gate of its own:

```console
$ pitmaster undepend db-backfill --on db-schema
removed 1 dependency from db-backfill: db-schema

$ pitmaster depend db-backfill --on db-schema
pitmaster: the gate refused: depend refuses db-backfill: db-backfill is done and would wait on db-schema, which is in_progress, so the edge is broken on … (violated:db-schema)
$ echo $?
1

$ pitmaster depend db-backfill --on db-schema --force "db-backfill was accepted before db-schema's judgment was withdrawn"
recorded 1 override on db-backfill (violated:db-schema): db-backfill was accepted before db-schema's judgment was withdrawn
added 1 dependency to db-backfill: db-schema
```

`db-backfill` is `done` and `db-schema` is back in progress, so that edge is
broken the moment it exists: the task it holds is already past both the gates
the edge would have held it at. Declaring it is the right thing to do — the
board should say what the work actually depended on — and the refusal is there so
that the act is a decision somebody made with a reason rather than a line nobody
noticed. Before this it was accepted in silence and bit at the close, a long way
from the line that caused it. The task now carries `!forced`, exactly as a forced
start on a blocked task does, because the state reached is the same one either
way.

**`violated` is not `blocked`, and that is load-bearing.** `--force` here waives
the one fact that the edge is broken on arrival, and not the `blocked:db-schema`
the edge creates. So the acceptance gate still refuses until `db-schema` is done
or the close is itself forced — which is the whole reason for declaring a
dependency. If the two were one fact, a dependency added late would gate nothing.

Nothing is erased by any of this. The event that set the tag, and the criteria
that were replaced, stay in the log and stay readable with `history`: what
changed is what folding them now yields. There is no verb that deletes a task or
renames one: an id, once added, is an id this log holds for ever.

### Two tasks that change the same code

Some tasks must not be worked on at once and have no order between them: whoever
goes second merges into what the first one rewrote, but either may go first. A
dependency says too much there. `conflict` says that much and no more:

```console
$ pitmaster conflict api-errors --with db-schema --reason "both change how the store reports an error"
api-errors now conflicts with db-schema

$ pitmaster start api-errors
pitmaster: the gate refused: the start gate refuses api-errors: api-errors conflicts with db-schema, which is in progress under dana (conflict:db-schema)
$ echo $?
1

$ pitmaster status --detail --tag unit=api
0 of 2 accepted (0%)
░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░
0 merged and unaccepted, 0 in progress, 0 ready, 2 blocked, 0 draft
origin  as this copy last heard, 18 events unpublished: push publishes them
sync    no shipment recorded

  api  0/2  ××

  × blocked   1 cell = 1 task

api
  × api-docs    blocked      the error body is documented        waits on api-errors
  × api-errors  blocked      the API returns a typed error body  conflicts with db-schema
```

**It holds a task only while the other is in progress.** Closing `db-schema`,
merging it or giving it back with `stop` lets `api-errors` start, and a
`retract` that puts `db-schema` back in progress holds it again. `start --force
<why>` starts it anyway, that once: a later start asks again. `ready` keeps its
meaning: a task the board calls `ready` is one `start` will not refuse, so a
task held this way is `blocked`, and the row says by what.

**It is declared once and belongs to both.** `show` and `history` of either task
carry it, and `unconflict` drops it from either end:

```console
$ pitmaster unconflict db-schema --with api-errors --reason "the error type moved out first"
db-schema no longer conflicts with api-errors
```

It is not a dependency, so it closes no cycle and does not keep a task from
being removed. Declaring one between two tasks that are both already in progress
is refused as `violated:<other>`, which `--force <why>` waives; the other way
past is to `stop` one of them.

**Work that has merged is started to be accepted, and a conflict does not hold
that.** Nobody is changing the same code by it, so a task whose work has merged
can be taken up, given back, taken up again and closed while the one it conflicts
with is in progress. While somebody has it, it holds the other task as any task in
progress does.

**Two of them in progress together is said for as long as it lasts.** Forcing a
start does it, and so do two acts nobody has to force: taking up merged work,
and a `retract`, which nothing holds back and which names the tasks it leaves
so. The row of each under `status --detail` says `in progress beside` the other,
as `show` does. `reconcile` warns of the pair unless an override covers it, and
one covers only the overlap it was recorded for. `stop` gives one of the two
back; to let both go on, `start --force <why>` takes one of them up over the
other.

**Two copies of the board cannot see each other.** Two starts through one
repository cannot both land, however close together. In two clones that have not
exchanged logs they can, and it shows when the second of them pushes and is told
the board has diverged. `status` says how fresh a copy is; `pull` before you
start.

**A pitmaster older than these two verbs refuses a log that holds either**, exit
`3`, and says to rebuild it, as below for a removal. Its `status` and `history`
print what they could read above that refusal, and there a task the conflict
holds can stand as `ready`. `unconflict` does not bring the older pitmaster
back: the conflict it drops stays in the log. A log that never held one reads as
it always did.

### What to start next

`next` lists every task that can be started now, the first to start on top, and
`prioritize` is how you say what matters:

```console
$ pitmaster prioritize api-docs --to 10 --reason "the release notes link to it"
set the priority of api-docs to 10

$ pitmaster next
api-errors  10  the API returns a typed error body  for api-docs, its own is 0

origin  as this copy last heard, 20 events unpublished: push publishes them
sync    no shipment recorded
```

A priority is a whole number, a higher one is more urgent, and a task nobody
gave one has 0. A negative one goes behind all of those. `add --priority` sets
it with the task, and so does `priority:` in a file. No gate reads it: `start`
takes a task of any priority.

**What an urgent task waits for is urgent.** `api-docs` cannot start before
`api-errors` is done, so `api-errors` counts as 10, and the line says whose
number that is. The same goes for a task held by a conflict: if the work in
progress that holds it waits for another task, that one has to be done first, so
it counts as the held one does. Nothing has to be raised by hand. Tasks with
equal numbers go in the order the board got them.

**The list can be started as a whole.** Everything on it is something `start`
takes, and no two of its tasks conflict: of two that do, the one that sorts
first is listed and the other is named under the list with what keeps it off. So
with one free slot start the first line, and with three the first three.
`--limit <n>` cuts the list to that many.

**A less urgent task gives way to a more urgent one it conflicts with**, even
where that one is not on the list, as long as nothing but conflicts keeps it
off: with work in progress, or with a task above it on the list. Started now,
the lesser one would keep it waiting after that work ends. So it is named under
the list too, with the task it gives way to, and no task on the list is in the
way of a more urgent one that is otherwise free to start. With nothing else to
start the slot is idle until the running work ends. Tasks with equal numbers do
not give way like this. Nor does anything give way to a task that also waits for
a dependency or for criteria, or that is held by work which cannot be accepted
yet, because it has no criteria or itself waits for an unfinished task. `start`
takes the lesser task all the same, and its brief says what it holds up.

`--tag unit=api` lists the tasks of one unit. Conflicts and priorities are still
judged over the whole board, so somebody working through another unit is not
handed a task that conflicts with one of yours.

**With nothing to start it says why**, and exits `0`:

```console
$ pitmaster next --tag unit=store
nothing to start

nearest to a start
  db-schema  in_progress  the events table gets a version column  dana

origin  as this copy last heard, 20 events unpublished: push publishes them
sync    no shipment recorded
```

Merged work nobody has accepted is not on the list, though `start` takes it:
that is how somebody takes it over to accept it. Where a task waits for that
acceptance, `next` names the merged work under the list, with the task that
waits, if the task is more urgent than everything listed or waits for nothing
else. What helps there is not to start the next line of the list but to take the
merged work up with `start` and accept it with `close`. Where somebody withdrew
an earlier acceptance the line says who and why, since the work may have to be
reworked first. Where nobody wrote its criteria the line says `no criteria`, and
`start` and `close` both refuse it until they are written. `status` lists all
merged work nobody has accepted, waited for or not.

A pitmaster older than `next` refuses a log that holds a priority, as below for
a removal.

### Taking a task off the board

A task nobody is going to do is neither finished nor unfinished work. Closing it
would count it as accepted, and leaving it where it is counts against the board
for as long as the board lasts. `remove` is for that task: it records that
nobody will do it, and why, and takes it out of every count.

```console
$ pitmaster add api-v0 "old clients still get the untyped error body" --tag unit=api
added api-v0: old clients still get the untyped error body

$ pitmaster remove api-v0 --reason "no client reads it any more"
removed api-v0 from the board: no client reads it any more

$ pitmaster status
1 of 6 accepted (17%)
██████████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░
0 merged and unaccepted, 3 in progress, 1 ready, 1 blocked, 0 draft
origin   as this copy last heard, 22 events unpublished: push publishes them
sync     no shipment recorded
removed  1 task
...
```

A removed task is in no total, no percentage, no bar and no group, and `graph`
leaves it out. The `removed` line is there only when there are any, and
`status --detail` lists them under it, each with its reason.

**It is one more recorded event, and it erases nothing.** `show` still prints
the task, `history` still prints everything that happened to it, and `restore`
puts it back where its definition says, a draft here because nobody wrote it any
criteria. Its tags, criteria, dependencies and recorded results are as they were:

```console
$ pitmaster restore api-v0 --reason "one client still does"
restored api-v0 to the board: one client still does

$ pitmaster remove api-v0 --reason "that client has moved off it"
removed api-v0 from the board: that client has moved off it

$ pitmaster history api-v0
api-v0  4 events
  added     dana  "old clients still get the untyped error body"  unit="api"
  removed   dana  "no client reads it any more"
  restored  dana  "one client still does"
  removed   dana  "that client has moved off it"
```

**Only a task nobody has begun can be removed**, and only one that nothing on
the board waits on. One in progress has a claim to give up first, with `stop`.
One that was accepted is work that happened, and hiding it would make the totals
wrong; `retract` is what withdraws an acceptance. One that something depends on
would leave that task waiting for ever, so the refusal names every such task:

```console
$ pitmaster remove api-errors --reason "the API is being replaced"
pitmaster: the gate refused: api-errors cannot be removed while these depend on it: api-docs; undepend drops the edge, or remove them first
$ echo $?
1
```

**A task whose work has merged stays on the board.** The merge happened, whatever
the task's state is now, and nothing withdraws a merge as `retract` withdraws an
acceptance, so nothing gets past this refusal. What is left to do with such a
task is accept it: start it, and close it.

`restore` asks about dependencies from the other end and is refused while
something the task depends on is itself removed. So nothing on the board ever
waits on a task that is not. A conflict holds up neither verb: nothing waits on
the task for it. Neither verb takes a `--force`: what gets past every
refusal but the one for merged work is an act of its own.

**A removed task takes no work**: `start`, `record` and `close` refuse it as
`removed`, which no `--force` waives, and the way past is `restore`. The verbs
that say what a task *is* — `tag`, `untag`, `criteria`, `depend`, `undepend` and
`unconflict` — still work on it. Nothing may come to depend on it or to conflict
with it, though, and its id is not free to `add` again: all three are exit `2`.

**A pitmaster older than these two verbs refuses a log that holds either**, exit
`3`, and says to rebuild it. Its `status` and `history` print what they could
read above that refusal, as they do for any log they cannot read whole, and there
a removed task stands where it did before. A log that holds neither event reads
as it always did.

### Attesting what a command could have settled

`--attest` is for the criteria no command settles. `db-schema` is in progress
again, and its `migration` criterion names one — so answering that by hand is
the other case, and sometimes the only honest one, because the command is broken
or the environment it ran in is gone. The write says so, at the one moment
anything can:

```console
$ pitmaster record db-schema --attest "migration=ran it by hand; the suite needs a database this machine has none of"
recorded 1 result for db-schema: migration
pitmaster: warning: --attest answered 1 criterion a command could have settled, and pitmaster runs no command:
  migration  $ "go test ./internal/store -run TestMigrate"
  the record will show each answered, exactly as a run would have left it, with the attestation in its data, where history db-schema prints it
  it will not show that nothing ran: a result's data is free-form, pitmaster reads nothing inside it, and no reading tells such an answer from one a run produced
  attest where that is the honest answer, as a broken command or a vanished environment makes it, and otherwise run it and record what it said against the tree it ran on
```

**It is a warning and nothing more.** The result is recorded, the exit code is
`0`, and nothing about the warning goes in the log: `history` shows the
attestation you wrote and no mark of this. A refusal would be answered by
deleting the `command` from the criterion, which hides the obligation itself
where this hides nothing. `close --attest` says it in the same words.

**It is written to standard error**, where the verbs' own output is not, so
whatever reads what a verb printed does not read this as part of it.

**Only the flag warns.** `record -f` and `close -f` never do, whatever the file
holds. pitmaster reads nothing inside a result, so all it could tell about an
answer stated in a file is that the criterion names a command — which is the act
to encourage, a run recorded when it happened against the tree it ran on. This
is the one thing a write knows that no reading of the record can: that the
answer came through a flag, which is a fact about the command you typed and not
a key in the record.

### The graph

`graph` writes what waits on what, in a language something else draws. The board
reports what holds each task a row at a time and `show` goes one edge deep from
one task; a chain is what neither of them shows.

```console
$ pitmaster graph
flowchart TD
  %% pitmaster: 6 tasks, 2 dependencies
  %% an arrow points from a task to what it waits on
  n0["api-docs: blocked"]
  n1["api-errors: ready"]
  n2["db-backfill: done"]
  n3["db-schema: in_progress"]
  n4["rotate-key: in_progress"]
  n5["typo: in_progress"]
  n0 --> n1
  n2 --> n3
```

Paste it into any Markdown viewer that draws Mermaid — a pull request, an issue,
a plan file — and it is a picture. Each node is a task's id and the state the
board reports for it, so an edge can be read: an edge out of a task that is
`done` is holding nothing, which is why `db-backfill` is startable and
`api-docs` is not. The nodes are numbered rather than named because a task id
may hold a character either language reserves, and the comment about the arrows
is in the document because both conventions are in use and the wrong one reads
the whole picture backwards.

Two tasks that conflict are joined by a broken line with no arrow, `n1 -.- n3`,
since neither goes first, and a comment says so in a document that holds one.

`--language dot` writes the same graph as Graphviz DOT, for a board big enough
to want Graphviz's layout:

```console
$ pitmaster graph --language dot
digraph pitmaster {
  // pitmaster: 6 tasks, 2 dependencies
...
```

Like every other reading, it comes from the log: nothing parses anything, and
nothing in the repository's files is consulted. Unlike `status`, it refuses a
log it cannot read whole rather than drawing what it could — a graph's whole
content is its edges, and an event that would not decode can leave a node drawn
and false, waiting on nothing, with nothing in the picture to say so. A
dependency cycle is drawn as it stands and named in a comment; writing an edge
that closes one is refused, so a cycle on a board came from a log something
other than pitmaster wrote.

## Reference

`pitmaster --help` lists every verb, grouped by whether it is about one task or
about the board, and `pitmaster <verb> --help` is the reference for one: what it
writes, what it refuses, and the file it reads where it reads one. What follows
is what that output does not carry.

### The forge verbs

`sync`, `reconcile` and `check` tie merges to tasks, and ask GitHub through
`gh`. A pull request body may carry a `Task: <id>` trailer: `sync` turns the
merge of one into a shipment, which is the only way a task becomes `shipped` --
a state a task reaches only if its work merged, and skips entirely otherwise;
`reconcile` reports where the board and the forge disagree about the same work;
`check` judges one pull request. The trailer is an enrichment and never an
obligation — a body naming no task passes with nothing reported, and a task may
be completed with no pull request at all.

**A trailer may name a task that was removed, and nothing breaks.** `sync`
records no shipment for it and carries on with the rest. `check` and `reconcile`
report it as they report a trailer naming a task the board does not hold,
`absent`, and say that it was removed. Work that merged under a removed task is
a reason to `restore` it, and the next `sync` then records the shipment.

**A shipment is an event like any other.** It says that a pull request naming
the task merged and that nobody has accepted the work yet, and it names the
pull request, its merge commit and what attributed it. Its actor is
`pitmaster sync`, because a merge is derived from the forge rather than typed by
anyone. So it reads in `history` as a line of its own —
`shipped  pitmaster sync  "owner/repo#7 merged at <sha>, attributed by …"` —
and in `show` and on the board as the state `shipped`. Nothing un-ships: a
shipment whose pull request was later reverted stays, and the revert's own pull
request is the next event.

**A shipped task is accepted by starting it and closing it**, like any other but
for one thing: no conflict holds that start, the work being finished.
`close` refuses one nobody has started, as `unclaimed`, so
somebody takes the claim first — which is the point, since accepting merged work
is a judgment somebody makes rather than a consequence of the merge.

**The trailer.** A line whose first word is `Task:`, matched case-insensitively,
anywhere in the body rather than only in a trailing block. A body may carry
several such lines, and one line may name several tasks separated by commas; the
same id twice is one answer. `Task: none` alone is refused, and that is a demand
of a trailer somebody chose to write rather than a demand for one: it says the
work was not task work and nothing about what it was instead, so it carries a
category — `Task: none plan`, or `Task: none (plan, registry)` for more than
one. Which categories a repository uses is that repository's business and
pitmaster checks none of them.

There is nothing to configure. `sync` and `reconcile` are told what to ask about
each time, and both flags are required: `--forge owner/repo`, repeatable because
work lands in more than one repository and numbers collide across them, and
`--since` an RFC 3339 time bounding the window of merges to read — with no
window, every pull request the repository has ever merged is in scope, and the
ones from before this board existed can name no task it holds. `check` is given
one body instead, with `--body <file>` or `--body -`, and `--pr owner/repo#number`
so every finding can name it; `--author` names who opened it, for a repository
that answers for a bot's pull requests itself. Authentication is `gh`'s, not
pitmaster's.

These three reach a forge, so the walkthrough cannot run them and no transcript
of them is shown. The shapes are:

```
pitmaster sync      --forge owner/repo --since 2026-12-01T00:00:00Z
pitmaster reconcile --forge owner/repo --since 2026-12-01T00:00:00Z
pitmaster check     --body body.md --pr owner/repo#7 [--author <who>]
```

### States

A task's state is folded from the log; nothing stores it. These are not a
sequence a task walks: `shipped` is for work that arrived through a merge, and
a task that merges nothing never enters it.

| State | |
|---|---|
| `draft` | defined, but nothing yet says what finishing it means |
| `blocked` | another task holds it: a dependency that is not done, or a task it conflicts with that is in progress |
| `ready` | its dependencies are done, nothing it conflicts with is in progress, and nobody has claimed it; which ready task to start is `next`'s to say |
| `in_progress` | somebody holds the claim |
| `shipped` | the work merged and nobody has accepted it, or its acceptance was withdrawn; `sync` alone records this, and only a task whose work merged is ever in it |
| `done` | accepted against its criteria, until a `retract` takes it back out |
| `removed` | nobody is going to do it, so it is counted nowhere, until a `restore` puts it back |
| `unadded` | the board holds no such task |

`show` on an id the board does not hold is not an error: it prints `state:
unadded` with `defined: false` and exits `0`. `defined: false` says the log
mentions that id — a dependency names it, say — and no `add` ever defined it.

### Exit codes

They are contract.

| Code | Meaning |
|---|---|
| `0` | it did what it was asked |
| `1` | refused: a gate said no, a `retract`, `remove` or `restore` was asked of a task it does not apply to, a reconciliation found two records disagreeing, a check failed a pull request, or `init` ran in a clone that already sees a board |
| `2` | the call was malformed, or the board will not take what it states |
| `3` | pitmaster could not carry it out: no log on the branch, a commit on it pitmaster did not write, a ref that does not exist, git or gh failed |

A gate's refusal is `1` and `--force` may waive it. A call stating something
that is not so is `2`, which no override covers: a duplicate id, a dependency
closing a cycle, a dependency on a removed task, a conflict the two already
have, a result naming a criterion its task does not declare, a result naming a
tree the repository does not hold, an act on a task nothing added, and a
`--force` with no reason or on a verb that was refused nothing. That last pair
is worth keeping apart from the gate's own kinds — a *result* naming a criterion
that does not exist is this `2`, while `undeclared` is a *dependency* naming a
task that does not exist, which is the gate's. A caller that treats `1` and `3`
alike will retry a refusal and give up on an outage.

A call typed wrong is `2` as well, and prints the usage of the command it
reached on standard error, ahead of the error: a verb or flag pitmaster does not
have, a missing or surplus argument, a flag given no value or one nothing
implements, a flag a verb cannot act without. A call typed right that states
something pitmaster will not take — a file that does not read, an id the board
already holds — prints the error alone, since the usage describes the command
line and that is not what was wrong.

### Flags

`--repo` is the repository (default `.`, which git resolves to the enclosing
one, so a verb runs from a subdirectory as well as from the root), `--branch`
the branch the log lives on (default `pitmaster-state`, and `pull` follows it
too), and `--actor` who the events record — required by every verb that writes,
usually as `PITMASTER_ACTOR` in the environment. There is no fallback to git's
`user.name`: an actor is the provenance of a judgment, and inferring it from a
git identity would record a judgment as somebody who typed nothing. The forge
verbs need none: `reconcile` and `check` write nothing, and the shipments `sync`
writes are its own, recorded under the actor `pitmaster sync`, because a merge
is derived rather than typed.

`--output` chooses a rendering, and `yaml` and `text` are its only two values.
`show` emits `yaml` by default, because a task read back is read by something;
`status`, `next` and `history` render `text` by default, because the flood bar,
the line to start and the account of what happened are written to be read as
they are. Any other value is a usage error naming the two. `graph` has none:
Mermaid and DOT are languages rather than renderings, and `--language` is what
chooses between them.

**Where a flag's value comes from.** The command line first, then
`PITMASTER_<FLAG>` in the environment, then a `--config` file. The environment
name is the flag's own in upper case with `-` and `.` turned into `_`, so
`--group-by` reads `PITMASTER_GROUP_BY` and `--log-level` reads
`PITMASTER_LOG_LEVEL`.

**`--config` names a file of flag values and nothing else.** Its keys are the
flags' long names, without the dashes, and a verb's own flags are read from it
as well as the ones above. Its format is YAML, JSON or TOML, and the file's
extension is what says which — a file with no extension, or one pitmaster's
config reader does not know, is an error rather than a guess. There is no
default path: no file is read unless `--config` names one.

```yaml
# pitmaster.yaml, for `pitmaster --config pitmaster.yaml status`
actor: dana
branch: pitmaster-state
group-by: unit
group:
  - store
  - api
```

`--on`, `--with`, `--tag` and `--attest` are command line only: the config
reader cannot represent a repeated flag whose values may contain a comma.
`--group` and `--forge` are repeated on the command line — `--group store
--group api` — and a comma does **not** split one: `--group store,api` asks for
a single group of that name, which nothing carries the tag for. In a config file
they are a list, as above. `--priority`, `--to` and `--limit` are command line
only as well: one left in the environment would rank every task added there, or
cut every list short, with nothing to say so.

### What a caller parses

Four documents, and this is their shape. `show <id>` is the one above, under
"Reading a task"; the other three are here, because a caller is told to read
them and nothing else showed them.

`status --output yaml` is every task the board was asked about, flat and in id
order, then the counts. It is flat on purpose: each task carries its own tags,
so a caller groups by whichever of them it cares about, which is why
`--group-by` and `--group` are refused alongside it.

```console
$ pitmaster status --output yaml --tag unit=api
tasks:
  - id: api-docs
    title: the error body is documented
    state: blocked
    tags:
      unit: api
    priority: 10
    blocked_on:
      - api-errors
    defined: true
  - id: api-errors
    title: the API returns a typed error body
    state: ready
    tags:
      area: server
      unit: api
    defined: true
  - id: api-v0
    title: old clients still get the untyped error body
    state: removed
    tags:
      unit: api
    defined: true
totals:
  tasks: 2
  unadded: 0
  draft: 0
  blocked: 1
  ready: 1
  in_progress: 0
  shipped: 0
  done: 0
  forced: 0
  removed: 1
freshness:
  events: 36
  origin:
    state: ahead
    local: e4ce9ef97f9fb1ded1c5b9fd6d9b4b55d668a505
    last_heard: dd18744862e8d927d155ee88d30c3dff593919ca
    unpublished: 25
    untaken: 0
  sync:
    shipments: 0
    last_at: 0
    last: ""
```

A blocked task says by what: `blocked_on` lists the dependencies that are not
done, and `blocked_by_conflict` the tasks in progress that it conflicts with. A
task in progress carries `in_progress_beside` where a task it conflicts with is
in progress too. A task also carries `claimant` where somebody holds it, and
`forced` with `forced_over` naming every refusal an override waived, lapsed ones
included. Every count is written even when it is zero, so a reader never has to
tell an absent count from a count of none. A removed task is listed with the
rest, since a caller looking for an id has to find it, and `totals.removed` is
the one count it is in: `tasks` and every other total leave it out, so the list
can be longer than `tasks` says.

`freshness` is the two lines a person reads, as values a caller branches on
rather than prose it would have to match — and a caller needs it more than a
person does, who can always run `pull` and look again. `origin.state` is one of
`no_remote`, `unheard`, `in_step`, `ahead`, `behind` and `diverged`, and nothing
else. `local` is the commit **this document's own `tasks` were folded from**,
which is the tip at the moment of the read and not whatever the branch holds by
the time you parse this — several agents append to one board, so the two are
different questions and this is the one you can act on. `last_heard` is the
commit this copy last heard origin's branch was at: `dd18744…`, the tip `push`
published twenty-five events ago.

`sync.last_at` is the position of the last shipment in the log, counting from
one, and zero where there is no shipment — so a `last_at` of zero means "none"
and never "the first event". `sync.last` names the task that shipment was
against. `freshness.events` is how many events the read decoded, which for a
whole log is its length; `totals` counts what `--tag` asked about, because
how fresh the log is, is not a property of any task on it.

`next --output yaml` is the list, and an empty one is `tasks: []`:

```console
$ pitmaster next --output yaml
tasks:
  - id: api-errors
    title: the API returns a typed error body
    tags:
      area: server
      unit: api
    priority: 0
    effective_priority: 10
    inherited_from: api-docs
freshness:
  events: 36
  origin:
    state: ahead
    local: e4ce9ef97f9fb1ded1c5b9fd6d9b4b55d668a505
    last_heard: dd18744862e8d927d155ee88d30c3dff593919ca
    unpublished: 25
    untaken: 0
  sync:
    shipments: 0
    last_at: 0
    last: ""
```

`effective_priority` is what a task sorts by and `priority` its own, both always
written; `inherited_from` names the task the first comes from where that is
another. `left_out` holds the tasks that could start and give way to one they
conflict with, which `conflicts_with` names: a task on the list, or a more
urgent one that is not on it because a conflict holds it too. `unaccepted` holds
the merged work to accept, with the tasks in `waited_for_by`, `no_criteria`
where nothing is written down to accept it by, and any `acceptance_withdrawn` as
`show` has it. `held`, there only when `tasks` is empty, holds the ones nearest
to a start, in `status`'s own keys. `waived` on a task names the refusals an
override already covers.

`history --output yaml` is the events. Each carries the task, its `kind`, its
`actor`, the `event` id that is the trailer of the commit that appended it, and
whatever that kind of event says: a `reason`, the one refusal an `overrides`
waived, the `results` a record or a close carried with their `data` whole. A
`--force` that waived two refusals is two `forced` entries, one per fact, with
the act's own event behind them.

```console
$ pitmaster history rotate-key --output yaml
task: rotate-key
events:
  - task: rotate-key
    kind: added
    actor: dana
    title: rotate the signing key
    event: 2a30d0a464bc66ff415fcff13766cd9467d02eaff717ee3bf170cca47ed609e6
  - task: rotate-key
    kind: forced
    actor: dana
    reason: a one-liner with no test to write
    overrides: incomplete
    event: 0d850326656bb87c667d36aad49250c0c9657d8b6bed334d84f88e90e5f6c047
  - task: rotate-key
    kind: started
    actor: dana
    event: ff3f2c2caa075f1c4c36cfc90bfb4b1ee894972120c69c637c88a94be2db172e
```

With no id it is `events:` alone, every task's in one list, and each entry names
its task as these do. The event ids will differ in yours: an event's id hashes
its own fields, the log tip it was appended at among them.

## The log

`pitmaster-state` is an orphan branch sharing no history with your own, so it
never appears in a diff or a merge. Nothing above ever switched branches or
touched a working tree: pitmaster writes its commits to that ref directly, which
is why the board can be read and written in the middle of your own work.

Its events are ordered by their position in the log and never by a clock, and
each one is content-addressed: an event's id is a hash of its own fields, so two
events saying the same thing about the same task at the same point in the log
are one event, and a change to any field is a different event. That id is the
`Pitmaster-Event` trailer of the commit that appended it, and it is what
`history --output yaml` carries as `event`, so `git log pitmaster-state` is what
dates one.

It is a public branch once you `push` it. A title, a reason and an attestation
go on it as written, so write one as you would write a commit message that
anybody can read.

**Every commit pitmaster writes carries a `Pitmaster-Event` trailer, and it
refuses to operate on a log whose commits do not.** A write appends nothing and
`push` publishes nothing. `status` prints the board it could read, then the
refusal, and exits `3`, because somebody repairing a log by hand needs to see
what it holds. (`git worktree add` prints two lines of its own here; the board
below is cut for length.)

```console
$ git worktree add ../log-branch pitmaster-state
Preparing worktree (checking out 'pitmaster-state')
HEAD is now at e4ce9ef pitmaster: recorded db-schema
$ git -C ../log-branch commit -q --allow-empty -m "tidy the log"
$ pitmaster status
1 of 6 accepted (17%)
██████████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░
0 merged and unaccepted, 3 in progress, 1 ready, 1 blocked, 0 draft
...
$ echo $?
3
```

`graph` and every verb that writes stop there instead, printing the refusal and
nothing else. This is the whole of it, and the second line is the one that says
which event the hand-made commit failed to record:

```console
$ pitmaster add banner "the banner needs a second look"
pitmaster: the log on refs/heads/pitmaster-state in . is not whole: the log holds a commit pitmaster did not write: commit 6c961bcaeb99a3856dc53022b5e55844343f06eb on refs/heads/pitmaster-state: it carries no Pitmaster-Event trailer, and every commit pitmaster writes carries one
commit 6c961bcaeb99a3856dc53022b5e55844343f06eb appended no event the log holds
--force does not cover this and no flag waives it: reset the branch, and the remote's copy of it, to the last commit whose trailer is whole -- git log --format='%H %(trailers:key=Pitmaster-Event,valueonly=true)' <branch> is where to look -- and then run the verb that records what the hand-made commit was reaching for, so that pitmaster writes it
$ echo $?
3
```

No flag waives that, and `--force` does not cover it: a force records each
override as an event, so it would have to append to the very head it was
excusing. The
remedy, which the refusal spells out, is to reset the branch to the last commit
whose trailer is whole, and then to run the verb that records what the hand-made
commit was reaching for. Here that is the commit just made, and nothing was
reaching for anything:

```console
$ git -C ../log-branch reset -q --hard HEAD~1
$ git worktree remove ../log-branch

$ pitmaster status --detail
1 of 6 accepted (17%)
██████████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░
0 merged and unaccepted, 3 in progress, 1 ready, 1 blocked, 0 draft
origin   as this copy last heard, 25 events unpublished: push publishes them
sync     no shipment recorded
removed  1 task
  api-v0  old clients still get the untyped error body  that client has moved off it

  (untagged)  0/2  ●●
  api         0/2  ○×
  store       1/2  █●

  █ accepted   ● in progress   ○ ready   × blocked   1 cell = 1 task

(untagged)
  ● rotate-key   in_progress  rotate the signing key                  dana  !forced
  ● typo         in_progress  fix the typo in the banner              sam

api
  × api-docs     blocked      the error body is documented            waits on api-errors
  ○ api-errors   ready        the API returns a typed error body

store
  █ db-backfill  done         existing rows get a version             !forced
  ● db-schema    in_progress  the events table gets a version column  dana

```

That is the board the whole walkthrough built: six tasks, one accepted, one
back in progress after its judgment was withdrawn, one held by a dependency,
one handed to a second actor, and two marked `!forced` — `rotate-key`, started
over the criteria nobody wrote, and `db-backfill`, which was made to wait on
unfinished work after it had already been accepted. The seventh task the
walkthrough added is the one it removed, and it is in none of those counts.

Its `origin` line is the point of that line, demonstrated on the guide's own
board: twenty-five events have been recorded since `push` ran, and nothing has
published one of them. Anybody reading the clone from the section above sees a
two-task board that looks complete. `pitmaster push` is the only thing that
changes that, and the line is the only thing that says it is owed.

It catches the hand that did not mean it — a `git commit` on the branch, an
event file edited in a worktree, a revert, a cherry-pick. It catches nobody who
means it: the trailer is one line anybody can copy.

## For agents

- Set `PITMASTER_ACTOR` to something that identifies you. Every write is refused
  without it, and every event carries it.
- **Start what `next` lists, from the top.** `pitmaster next --limit 1` is the
  task for one free slot, and `--limit 3` three that can run side by side. Do
  not choose from `status`: a task that is `ready` there may conflict with one
  that goes first, and nothing there says which matters. If the order looks
  wrong, `prioritize` with a `--reason` is how to change it. When `start` says
  it lost a race, run `next` again.
- `start <id>` is how you get the task statement. Read the brief it prints: it
  carries the criteria you must answer, which of them a command could settle,
  and the refusals standing against you.
- **`obligation: command` is not a record that the command ran.** It says the
  criterion names one, which is a fact about the task rather than about your
  answer; pitmaster runs no command and reads nothing inside a result, so
  attesting a `command` criterion by hand leaves a board that reads exactly as
  it would have had you run it. Run it, record what it said against the tree it
  ran on, and leave `attest` for the criteria no command settles. An `--attest`
  that answers one anyway is warned about on standard error and recorded all the
  same: read the warning rather than filtering it, because it is the only thing
  that will ever say this, and nothing in the record you leave behind will.
- **Editing a file to change a task is a defect, not a shortcut.** Nothing in the
  repository's files — plans, indexes, generated graphs — changes what pitmaster
  consults, and no commit you make on the log branch will be read as state. If a
  gate refuses, either do the work or run the verb again with `--force <why>`.
- **`--force <why>` waives everything the verb refuses at that moment, not one
  refusal.** Run the verb, read every refusal it printed, and only then decide:
  the flag takes no list, so there is no narrowing it. On a verb that was refused
  nothing it is exit `2`. Do not set `PITMASTER_FORCE`: it is not read, and that
  is deliberate.
- **Do not assume an override you recorded covers the next act.** Only a
  dependency's does — `blocked` and `undeclared` — because it settles that the
  work goes ahead without that task. Every other fact is how things stood when
  somebody acted and is asked again, so a forced `start` on a task with no
  criteria still meets `incomplete` at the close, and one forced past a
  `conflict` meets it at the next start. `show --output text` writes `carries to
  every gate that asks`, `asked again at every gate` or, of a criterion, `asked
  again at every close` against each override that stands; read that line rather
  than inferring from the name.
- Record each result when it happens, naming the tree it ran against, rather than
  assembling them at close time against trees that have since moved.
- Parse `status --output yaml`, `next --output yaml`, `show <id>` and `history
  <id> --output yaml`, not the text renderings. The first and the third say
  where a task stands, the second what to start; the last says what happened to
  it, with every result's `data`. Their shapes are under "What a caller parses".
  Do not set `PITMASTER_OUTPUT` and expect `graph` to follow it: a graph
  language is `--language`, which is the whole reason it is not `--output`.
- **Read `freshness` before acting on a board.** `origin.state` says whether
  this copy is the current one, as of what it last heard; `unheard` and
  `no_remote` mean nobody else can see what you record here, and `behind` means
  `pull` has something to take. You cannot re-run `pull` and eyeball the board
  the way a person can, so this is the only thing standing between you and a
  decision made against a stale copy.
- `pitmaster <verb> --help` states what that verb refuses and why. Read it
  before deciding a refusal is a bug.
- **After a `retract`, answer every criterion again.** `close` takes none of the
  answers recorded before it, and `show` says `answered: false` of each. Read the
  reason in `acceptance_withdrawn`, put right what it names, and record what you
  see now rather than copying the old answer out of `history`.
- A result is recorded against work somebody is doing: `record` and `close` both
  refuse a task nobody has started as `unclaimed`, and one already done as
  `accepted` or taken off the board as `removed`, which no `--force` waives.
  Start it first — a task that is `shipped` included, which is how merged work
  comes to be accepted.
- **A task nobody is going to do is removed, not closed.** `close` counts it as
  accepted work; `remove <id> --reason <why>` takes it out of the totals and
  keeps its history. That is a decision about the plan rather than about the
  work, so do not make it for a task you were handed and cannot finish: `stop`
  gives that one back. In `status --output yaml` a removed task is still in
  `tasks`, with `state: removed`.
- In a fresh clone, `pull` before reading the board. `init` there is refused,
  exit `1`, once the clone has heard of a published board; one published since
  its last fetch it cannot see, and an `init` then forks the log for good.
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
