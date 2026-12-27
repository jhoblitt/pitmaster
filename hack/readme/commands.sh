#!/bin/bash
# Every command README.md states, in the order it states them, against throwaway
# repositories. A non-zero exit where the README implies success, or a zero exit
# where it states a refusal, is a defect in the guide.
#
#   usage: commands.sh [/path/to/pitmaster] [/path/to/work-dir]
#
# hack/readme/verify.sh is what runs this and then diffs the transcripts.
#
# Part A replays the transcripts, command for command and argument for argument.
# Part B exercises every synopsis form the Reference half states but does not
# show a transcript for. Part A ends by breaking its own log, so it runs last in
# its repository.
set -u
PM=${1:-$PWD/bin/pitmaster}
SCRATCH=${2:-$PWD/.superpowers/scratch}
[ -x "$PM" ] || { echo "no pitmaster binary at $PM" >&2; exit 2; }

fails=0
total=0

# ok <expected-exit> <args...>
ok() {
	want=$1
	shift
	total=$((total + 1))
	printf '\n$ pitmaster %s\n' "$*"
	"$PM" "$@"
	got=$?
	if [ "$got" != "$want" ]; then
		printf '!! expected exit %s, got %s\n' "$want" "$got"
		fails=$((fails + 1))
	else
		printf '[exit %s]\n' "$got"
	fi
}

# okpipe <expected-exit> <stdin> <args...>: the -f - and --body - forms
okpipe() {
	want=$1
	in=$2
	shift 2
	total=$((total + 1))
	printf '\n$ ... | pitmaster %s\n' "$*"
	printf '%s' "$in" | "$PM" "$@"
	got=$?
	if [ "$got" != "$want" ]; then
		printf '!! expected exit %s, got %s\n' "$want" "$got"
		fails=$((fails + 1))
	else
		printf '[exit %s]\n' "$got"
	fi
}

# oksh <expected-exit> <command...>: a shell command the README shows beside the
# pitmaster ones (git, cat)
oksh() {
	want=$1
	shift
	total=$((total + 1))
	printf '\n$ %s\n' "$*"
	"$@"
	got=$?
	if [ "$got" != "$want" ]; then
		printf '!! expected exit %s, got %s\n' "$want" "$got"
		fails=$((fails + 1))
	else
		printf '[exit %s]\n' "$got"
	fi
}

# scaffold is Part B's world, and Part B's only: a repository with a commit and
# a remote, built here rather than from the guide, because Part B exercises the
# synopsis forms the Reference half states rather than replaying a walkthrough.
#
# Part A builds nothing. It starts in an empty directory and runs the guide's
# own commands, including the ones that make the repository and the remote,
# which is the whole of this harness's value: a harness that supplies a
# prerequisite the guide omits reports a guide nobody can follow as correct.
# That is how `pitmaster push` came to be shown passing in a guide whose stated
# prerequisite -- "a git repository with at least one commit" -- cannot satisfy
# it.
scaffold() {
	d=$1
	rm -rf "$d" "$d-remote.git"
	mkdir -p "$d"
	cd "$d" || exit 1
	git init -q -b main .
	git config user.email readme@example.com
	git config user.name "the guide"
	echo "the repository pitmaster tracks" > README.md
	git add README.md
	git commit -q -m "the repository pitmaster tracks"
	git init -q --bare "$d-remote.git"
	git remote add origin "$d-remote.git"
}

###############################################################################
printf '\n############ Part A: the transcripts ############\n'
###############################################################################

# An empty directory, which is all the guide asks a reader to have.
rm -rf "$SCRATCH/part-a"
mkdir -p "$SCRATCH/part-a"
cd "$SCRATCH/part-a" || exit 1

# "Usage": the repository the walkthrough tracks is the guide's first block
oksh 0 mkdir board-demo
cd board-demo || exit 1
oksh 0 git init -q -b main .
oksh 0 git config user.name dana
oksh 0 git config user.email dana@example.com
echo "the repository pitmaster tracks" > README.md
printf '\n$ echo "the repository pitmaster tracks" > README.md\n'
oksh 0 git add README.md
oksh 0 git commit -q -m "the repository pitmaster tracks"

export PITMASTER_ACTOR=dana
ok 0 init
ok 0 add db-schema "the events table gets a version column" --tag unit=store
ok 0 add db-backfill "existing rows get a version" --tag unit=store
ok 0 depend db-backfill --on db-schema
ok 0 criteria db-schema --name migration \
	--text "the migration adds the column and the store reads it" \
	--command "go test ./internal/store -run TestMigrate"
ok 0 criteria db-schema --name rollback --text "the migration is reversible"
ok 0 criteria db-backfill --name backfilled \
	--text "every row has a version" \
	--command "go test ./internal/store -run TestBackfill"
ok 0 status --detail
ok 0 next
ok 1 start db-backfill
ok 0 start db-schema

cat > migration.yaml <<YAML
results:
  - criterion: migration
    tree: $(git rev-parse "HEAD^{tree}")
    data:
      exit: 0
      tail: |
        ok  example.com/app/internal/store  0.42s
YAML
printf '\n$ cat > migration.yaml <<YAML ... YAML\n'
cat migration.yaml

ok 0 record db-schema -f migration.yaml
ok 0 show db-schema
ok 1 close db-schema
ok 0 close db-schema --attest "rollback=reverted on a copy of staging, the column came back"
ok 0 start db-backfill

cat > backfill.yaml <<YAML
results:
  - criterion: backfilled
    tree: $(git rev-parse "HEAD^{tree}")
    data:
      exit: 0
      tail: |
        ok  example.com/app/internal/store  1.10s
YAML
printf '\n$ cat > backfill.yaml <<YAML ... YAML\n'
cat backfill.yaml

ok 0 close db-backfill -f backfill.yaml
ok 0 status

# "Publishing the board": push needs a remote, and the guide makes one here.
# Both commands are the guide's own, run from the repository it runs in.
rm -rf ../board-remote.git ../board-clone
oksh 0 git init -q --bare ../board-remote.git
oksh 0 git remote add origin ../board-remote.git
ok 0 push
# The board's origin line, now that this copy has published. The guide shows it
# here because this is the command that changes it.
ok 0 status

# "Reading the board from a clone": the clone the guide tells a reader to make
oksh 0 git clone -q ../board-remote.git ../board-clone
cd ../board-clone || exit 1
ok 3 status
ok 1 init
ok 0 pull
ok 0 status
ok 0 pull
# The path the guide prints, not an absolute one saved before the clone: a
# reader who follows the guide verbatim has only this to get back with, and a
# guide whose cd is wrong runs the rest of the walkthrough in the clone.
cd ../board-demo || exit 1

# "Forty tasks at once"
cat > tasks.yaml <<'YAML'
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
ok 0 add -f tasks.yaml
ok 2 add -f tasks.yaml

# "The refusal you will meet first"
ok 0 add typo "fix the typo in the banner"
ok 1 start typo
ok 0 criteria typo --name fixed --text "the banner spells it right"
ok 0 start typo
ok 0 add rotate-key "rotate the signing key"
ok 0 start rotate-key --force "a one-liner with no test to write"
# The hole the mechanical carry rule left, now closed: `incomplete` is about the
# task's own definition, so the acceptance gate asks it again whatever the start
# was forced past.
ok 1 close rotate-key

# "Reading a task, and acting on what it says"
ok 0 show typo --output text
# The one refusal no override reaches, shown where the guide states the kinds.
# The force is refused, exit 1 as the unforced start would have been, and no row
# for a task nobody added is written -- which the forced start used to leave.
ok 1 start ghost --force "it exists somewhere else"
ok 0 stop typo --reason "the banner is being rewritten instead"
ok 0 start typo --actor sam
ok 1 close db-schema --force "the rollback was checked again"
ok 0 retract db-schema --reason "the migration was reversible only on an empty table"
ok 1 close db-schema
ok 0 history db-schema

# "Changing a task"
ok 0 tag db-schema area=store --reason "it is the store unit's after all"
ok 0 untag db-schema area --reason "it is not"
cat > criteria.yaml <<'YAML'
criteria:
  - name: migration
    text: the migration adds the column, the store reads it, and it reverses on a full table
    command: go test ./internal/store -run TestMigrate
  - name: rollback
    text: the migration is reversible on a table with rows in it
YAML
printf '\n$ cat > criteria.yaml <<YAML ... YAML\n'
cat criteria.yaml

ok 0 criteria db-schema -f criteria.yaml
ok 0 undepend db-backfill --on db-schema
ok 1 depend db-backfill --on db-schema
ok 0 depend db-backfill --on db-schema --force "db-backfill was accepted before db-schema's judgment was withdrawn"

# "Two tasks that change the same code". The conflict is dropped again, so that
# the sections after it show the board as they find it.
ok 0 conflict api-errors --with db-schema --reason "both change how the store reports an error"
ok 1 start api-errors
ok 0 status --detail --tag unit=api
ok 0 unconflict db-schema --with api-errors --reason "the error type moved out first"

# "What to start next"
ok 0 prioritize api-docs --to 10 --reason "the release notes link to it"
ok 0 next
ok 0 next --tag unit=store

# "Taking a task off the board". api-v0 is removed twice, with a restore between
# them, so that what the guide's later sections show is a board with one task off
# it and a history that says how it came to be.
ok 0 add api-v0 "old clients still get the untyped error body" --tag unit=api
ok 0 remove api-v0 --reason "no client reads it any more"
ok 0 status
ok 0 restore api-v0 --reason "one client still does"
ok 0 remove api-v0 --reason "that client has moved off it"
ok 0 history api-v0
ok 1 remove api-errors --reason "the API is being replaced"

# "Attesting what a command could have settled". The warning this prints goes to
# standard error, which this harness folds into the log with everything else, so
# the transcript the guide shows is compared with it like any other.
ok 0 record db-schema --attest "migration=ran it by hand; the suite needs a database this machine has none of"

# "The graph"
ok 0 graph
ok 0 graph --language dot

# "What a caller parses", in the Reference half, which the guide states before
# "The log" and so runs here: the two documents a caller is told to read.
ok 0 status --output yaml --tag unit=api
ok 0 next --output yaml
ok 0 history rotate-key --output yaml

# "The log": broken on purpose, then repaired by the commands the guide gives,
# so that a reader who follows it verbatim ends with a board that reads.
oksh 0 git worktree add ../log-branch pitmaster-state
oksh 0 git -C ../log-branch commit -q --allow-empty -m "tidy the log"
ok 3 status
# The guide shows the whole refusal against a write, which prints it and
# nothing else, because status prints the board in front of it.
ok 3 add banner "the banner needs a second look"
oksh 0 git -C ../log-branch reset -q --hard HEAD~1
oksh 0 git worktree remove ../log-branch
ok 0 status --detail

###############################################################################
printf '\n############ Part B: every synopsis form ############\n'
###############################################################################

scaffold "$SCRATCH/readme-b"
TREE=$(git rev-parse "HEAD^{tree}")

# Exit 3 before the log exists, and --repo / --branch
ok 3 status
ok 3 show T-9
ok 0 init
ok 0 init
ok 0 --branch other-board init
ok 0 --branch other-board status
rm -rf "$SCRATCH/readme-nolog"
mkdir -p "$SCRATCH/readme-nolog"
git init -q -b main "$SCRATCH/readme-nolog"
ok 3 --repo "$SCRATCH/readme-nolog" status

# --actor is required by every verb that writes
unset PITMASTER_ACTOR
ok 2 add T-9 "a task"
export PITMASTER_ACTOR=dana

# Defining a task
ok 0 add T-9 "the harness's parts-retired check" --tag unit=T
cat > one.yaml <<'YAML'
id: V33
title: the verdict function
tags:
  unit: V
YAML
ok 0 add -f one.yaml
ok 0 depend T-9 --on V33
ok 0 undepend T-9 --on V33
ok 0 depend T-9 --on V33
ok 0 tag T-9 area=tooling owner=nobody
ok 0 untag T-9 area owner
ok 0 tag T-9 area=tooling --reason "it is the tooling unit's after all"
ok 0 untag T-9 area --reason "it is not"
ok 0 criteria T-9 --name gc-column --text "the GC column sums the 32 shards" --command "go test ./internal/sched"
cat > crit.yaml <<'YAML'
criteria:
  - name: shard-sum
    text: the shard column sums all 32 shards
    command: go test ./internal/sched -run TestShardSum
  - name: withdrawn
    text: if the check is withdrawn instead, README.md says so
YAML
ok 0 criteria V33 -f crit.yaml
# Refused outright
ok 2 add T-9 "a second task with one id"
ok 2 depend T-9 --on ghost
ok 2 depend V33 --on T-9
printf 'id: B1\ntitle: t\nnotes: an unknown key\n' > badkey.yaml
ok 2 add -f badkey.yaml
# A file in any order, and in several documents: B2 waits on a task stated after
# it, and what show --spec prints for the two is a file again.
okpipe 0 '---
tasks:
  - {id: B2, title: the second half, dependencies: [B3], conflicts: [B4]}
  - {id: B3, title: the first half}
---
id: B4
title: the other way to do it
conflicts: [B2]
---
' add -f -
okpipe 2 'tasks:
  - {id: B5, title: one, dependencies: [B6]}
  - {id: B6, title: two, dependencies: [B5]}
' add -f -
printf '\n$ (for id in B2 B3 B4; do pitmaster show "$id" --spec || exit; echo ---; done) > specs.yaml\n'
(for id in B2 B3 B4; do "$PM" show "$id" --spec || exit; echo ---; done) > specs.yaml
# A mistyped id in that loop is not a copy without the task.
if (for id in B2 B33 B4; do "$PM" show "$id" --spec || exit; echo ---; done) > part.yaml; then exit 1; fi
rm -rf "$SCRATCH/readme-b-other"
git init -q -b main "$SCRATCH/readme-b-other"
git -C "$SCRATCH/readme-b-other" -c user.name=dana -c user.email=dana@example.com commit -q --allow-empty -m "another repository"
ok 0 --repo "$SCRATCH/readme-b-other" init
ok 0 --repo "$SCRATCH/readme-b-other" add -f specs.yaml

# Doing the work
ok 0 start V33
ok 0 stop V33 --reason "handing the claim back"
ok 0 start V33
cat > results.yaml <<YAML
results:
  - criterion: shard-sum
    tree: $TREE
    data:
      exit: 0
      tail: |
        ok  example.com/app/internal/sched  4.1s
YAML
ok 0 record V33 -f results.yaml
okpipe 0 'results:
  - criterion: shard-sum
    data:
      exit: 0
' record V33 -f -
ok 0 record V33 --attest "withdrawn=not withdrawn; the check was made real"
# the result file's own refusals
printf 'results:\n  - criterion: shard-sum\n    tree: %s\n    data:\n      exit: 0\n' "${TREE:0:7}" > abbrev.yaml
ok 2 record V33 -f abbrev.yaml
printf 'results:\n  - criterion: nosuch\n    data:\n      exit: 0\n' > nosuch.yaml
ok 2 record V33 -f nosuch.yaml
printf 'results:\n  - criterion: shard-sum\n    task: V33\n    data:\n      exit: 0\n' > taskkey.yaml
ok 2 record V33 -f taskkey.yaml
# show, in each rendering, and the defined spelling echoed back
ok 0 show nosuch
ok 0 show V33
ok 0 show v33
ok 0 show V33 --spec
ok 0 show V33 --output text
ok 2 show V33 --spec --output text
ok 0 close V33
# A task already accepted: nothing to start, to record against or to accept, and
# no --force reaches any of them.
ok 1 close V33
ok 1 start V33
ok 1 start V33 --force "one more look"
ok 1 record V33 --attest "withdrawn=looked again"
ok 1 record V33 --attest "withdrawn=looked again" --force "one more look"
# The retraction takes the answers with it, so each criterion is answered again.
ok 0 retract V33 --reason "the shard sum was wrong after all"
ok 1 close V33
ok 0 record V33 -f results.yaml
ok 1 close V33
ok 0 close V33 --attest "withdrawn=looked again"
# --force: it waives every refusal standing at that moment, takes the reason as
# its value, and is refused where the verb was refused nothing.
ok 0 add S1 "the first script"
ok 1 start S1
ok 2 start S1 --force "   "
ok 2 start S1 --force
ok 0 start S1 --force "the script is a one-liner, and nothing says what finishing it means"
ok 0 criteria S1 --name quick --text "it runs"
ok 2 record S1 --attest "quick=ran it by hand" --force "nothing is refused"
okpipe 0 'results:
  - criterion: quick
    data:
      attest: ran it by hand
' close S1 -f -
ok 0 start T-9
# T-9's gc-column names a command, so this is close --attest answering one a
# command could have settled: it warns on standard error and accepts anyway,
# which is the exit this asserts. Part B keeps it rather than running the
# command: the form the Reference half states is `close <id> --attest`, and
# this is the half of it a warning now attaches to. The unwarned half is
# `record V33 --attest "withdrawn=..."` above, whose criterion names none.
ok 0 close T-9 --attest "gc-column=read the column by hand"

# depend's own gate: an edge onto work already begun, waiting on something that
# is not done, is refused as violated:<other>. --force waives that one fact and
# not the blocked it creates, so the acceptance still waits for the dependency.
ok 0 add S3 "the third script"
ok 0 add S2 "the second script"
ok 0 criteria S2 --name runs --text "it runs"
ok 0 start S2
ok 1 depend S2 --on S3
ok 2 depend S2 --on V33 --force "V33 is done, so nothing is refused"
ok 0 depend S2 --on S3 --force "S3 turned out to be a prerequisite after all"
ok 1 close S2 --attest "runs=it runs"
ok 0 close S2 --attest "runs=it runs" --force "S3 is not going to be done this quarter"

# What a waiver reaches: only a dependency's override carries to a later act.
# Every other fact is how things stood when somebody acted and is asked again, so
# each act that meets one carries its own --force.
ok 0 add S4 "nothing says what finishing it means"
ok 0 start S4 --force "the criteria are being written"
ok 1 close S4
ok 0 close S4 --force "it was finished before anybody defined finishing it"

# A conflict: two tasks never in progress together, whichever is named, and a
# gate of its own where they already are.
ok 0 add S7 "one half of the runner"
ok 0 add S8 "the other half"
ok 0 criteria S7 --name runs --text "it runs"
ok 0 criteria S8 --name runs --text "it runs"
ok 0 conflict S7 --with S8
ok 2 conflict S8 --with S7
ok 2 conflict S7 --with S7
ok 2 conflict S7 --with nosuch
ok 2 conflict S7
ok 0 start S7
ok 1 start S8
ok 0 start S8 --force "the halves do not meet"
ok 0 stop S8 --reason "handing it over"
ok 1 start S8
ok 0 start S8 --force "they still do not"
ok 0 unconflict S8 --with S7
ok 2 unconflict S7 --with S8
ok 1 conflict S7 --with S8
ok 0 conflict S7 --with S8 --force "they turned out to meet after all"
ok 0 show S7 --spec
ok 0 graph
ok 0 stop S7 --reason "S8 goes first"
ok 1 start S7
ok 0 remove S7 --reason "S8 took it over"
ok 2 conflict S3 --with S7

# Priorities, and what they put on top. S10 waits for S9 and S11 conflicts with it.
ok 0 add S9 "what the urgent one waits for"
ok 0 add S10 "the urgent one" --priority 90
okpipe 0 'id: S11
title: the same code as S9
conflicts: [S9]
priority: -1
criteria: [{name: runs, text: it runs}]
' add -f -
ok 0 criteria S9 --name runs --text "it runs"
ok 0 depend S10 --on S9
ok 0 next --limit 1
ok 0 next --limit 3 --tag unit=nosuch
ok 0 prioritize S11 --to 100 --reason "it unblocks the release"
ok 0 next
ok 2 next --limit 0
ok 2 prioritize S11
ok 2 prioritize S11 --to 1.5
ok 2 prioritize nosuch --to 1
ok 2 add S12 "a task" --priority high

# Taking a task off the board and putting it back. Neither waives anything, so
# neither takes a --force.
ok 2 remove V33
ok 1 remove V33 --reason "nobody needs it"
ok 2 remove nosuch --reason "nobody needs it"
ok 0 add S5 "the fifth script"
ok 0 add S6 "the script that calls it"
ok 0 depend S6 --on S5
ok 0 start S5 --force "to see what it takes"
ok 1 remove S5 --reason "nobody needs it"
ok 0 stop S5 --reason "nobody needs it"
ok 1 remove S5 --reason "nobody needs it"
ok 0 remove S6 --reason "nobody needs it"
ok 1 remove S6 --reason "nobody needs it"
ok 0 remove S5 --reason "nobody needs it"
ok 1 restore S6 --reason "somebody does"
# What a removed task is can still be said. It takes no work, no --force reaches
# it, and nothing may come to depend on it.
ok 0 criteria S5 --name runs --text "it runs"
ok 0 tag S5 unit=T
ok 1 start S5
ok 1 start S5 --force "one more look"
ok 1 record S5 --attest "runs=it runs"
ok 1 close S5 --attest "runs=it runs"
ok 2 depend S3 --on S5
ok 2 add S5 "a second fifth script"
ok 0 show S5
ok 0 show S5 --output text
ok 0 history S5
ok 2 restore S5
ok 0 restore S5 --reason "somebody does"
ok 1 restore S5 --reason "somebody does"
ok 2 restore S5 --reason "somebody does" --force "why"

# The board and the record
ok 0 status
ok 0 status --detail
ok 0 status --detail --tag unit=T
ok 0 status --color always
ok 0 status --color never
ok 2 status --color sometimes
ok 0 status --output yaml --color always
ok 0 status --tag unit=T
ok 0 status --tag unit=T --tag area=tooling
ok 0 status --group-by area
ok 0 status --group V --group T
ok 0 status --output yaml
ok 0 status --output yaml --tag unit=T
ok 0 status --output yaml --detail
ok 2 status --output yaml --group-by area
ok 2 status --output yaml --group V
ok 0 graph
ok 0 graph --language dot
ok 2 graph --language svg
ok 2 graph --output yaml
ok 0 push
ok 0 push
printf 'Adds the typed error body.\n\nTask: S1\n' > body.md
ok 0 check --body body.md --pr owner/repo#7
printf 'An unrelated dependency bump.\n' > plain.md
ok 0 check --body plain.md
okpipe 0 'A body naming no task.
' check --body -
printf 'Bumps a dependency.\n\nTask: S1\n' > bot.md
ok 0 check --body bot.md --author dependabot --pr owner/repo#8
printf 'Adds a thing.\n\nTask: nosuch\n' > ghost.md
ok 1 check --body ghost.md --pr owner/repo#9
printf 'Adds a thing.\n\nTask: S6\n' > removed.md
ok 1 check --body removed.md --pr owner/repo#10
ok 2 sync --forge owner/repo
ok 2 reconcile --forge owner/repo

# "For agents" claims that init forks the log in a clone that has not heard of
# the published board, and that push then refuses it. Nothing in the README shows
# that transcript, so it is checked here rather than in Part A, whose commands
# are compared to the guide's by position.
rm -rf "$SCRATCH/readme-b-clone"
oksh 0 git clone -q "$SCRATCH/readme-b-remote.git" "$SCRATCH/readme-b-clone"
cd "$SCRATCH/readme-b-clone" || exit 1
ok 1 init
oksh 0 git update-ref -d refs/remotes/origin/pitmaster-state
ok 0 init
ok 0 add forked "a task on a second log"
ok 3 push

printf '\n############ %s commands, %s failures ############\n' "$total" "$fails"
exit "$fails"
