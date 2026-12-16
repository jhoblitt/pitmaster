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

# newrepo is EXACTLY what README.md says a reader needs and nothing more: a git
# repository with at least one commit. No remote in particular -- the guide used
# to be checked against a repository it never told anybody to build, which is
# how `pitmaster push` came to be shown passing in a guide whose own stated
# prerequisite cannot satisfy it. A section that needs a remote now runs the
# commands the guide prints for making one, through oksh, like any other.
newrepo() {
	d=$1
	rm -rf "$d"
	mkdir -p "$d"
	cd "$d" || exit 1
	git init -q -b main .
	git config user.email readme@example.com
	git config user.name "the guide"
	echo "the repository pitmaster tracks" > README.md
	git add README.md
	git commit -q -m "the repository pitmaster tracks"
}

###############################################################################
printf '\n############ Part A: the transcripts ############\n'
###############################################################################

newrepo "$SCRATCH/readme-a"

# "Usage"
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
ok 0 status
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
A=$PWD
rm -rf ../board-remote.git ../board-clone
oksh 0 git init -q --bare ../board-remote.git
oksh 0 git remote add origin ../board-remote.git
ok 0 push

# "Reading the board from a clone": the clone the guide tells a reader to make
oksh 0 git clone -q ../board-remote.git ../board-clone
cd ../board-clone || exit 1
ok 3 status
oksh 0 git fetch origin pitmaster-state:pitmaster-state
ok 0 status
cd "$A" || exit 1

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
ok 0 force rotate-key --overrides start:incomplete --reason "a one-liner with no test to write"
ok 0 start rotate-key

# "The log": this breaks the log, so nothing follows it in this repository
oksh 0 git worktree add ../log-branch pitmaster-state
oksh 0 git -C ../log-branch commit -q --allow-empty -m "tidy the log"
ok 3 status

###############################################################################
printf '\n############ Part B: every synopsis form ############\n'
###############################################################################

newrepo "$SCRATCH/readme-b"
TREE=$(git rev-parse "HEAD^{tree}")
# Part B states its own world rather than replaying the guide's, and it exercises
# push, so it makes the remote with the same two commands the guide prints.
rm -rf ../board-b-remote.git ../board-b-clone
git init -q --bare ../board-b-remote.git
git remote add origin ../board-b-remote.git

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
ok 0 retract V33 --reason "the shard sum was wrong after all"
ok 0 close V33
# force: the refusal must be one the gate is raising
ok 0 add S1 "the first script"
ok 1 start S1
ok 1 force S1 --overrides start:blocked:V33 --reason "the wrong refusal"
ok 0 force S1 --overrides start:incomplete --reason "the script is a one-liner"
ok 0 start S1
ok 1 close S1
ok 0 criteria S1 --name quick --text "it runs"
okpipe 0 'results:
  - criterion: quick
    data:
      attest: ran it by hand
' close S1 -f -
ok 0 start T-9
ok 0 close T-9 --attest "gc-column=read the column by hand"

# The board and the record
ok 0 status
ok 0 status --tag unit=T
ok 0 status --tag unit=T --tag area=tooling
ok 0 status --group-by area
ok 0 status --group V --group T
ok 0 status --output yaml
ok 0 status --output yaml --tag unit=T
ok 2 status --output yaml --group-by area
ok 2 status --output yaml --group V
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
ok 2 sync --forge owner/repo
ok 2 reconcile --forge owner/repo

# "Reading the board from a clone" also claims that init in a clone forks the
# log and that push then refuses it. Nothing in the README shows that
# transcript, so it is checked here rather than in Part A, whose commands are
# compared to the guide's by position.
oksh 0 git clone -q ../board-b-remote.git ../board-b-clone
cd ../board-b-clone || exit 1
ok 0 init
ok 0 add forked "a task on a second log"
ok 3 push

printf '\n############ %s commands, %s failures ############\n' "$total" "$fails"
exit "$fails"
