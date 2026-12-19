#!/bin/bash
# The README's guarantee, checked: every command it states runs, and the output
# it shows is the output that run produced.
#
#   make build && hack/readme/verify.sh
#
# commands.sh runs every command README.md states against throwaway repositories
# under .readme-check/ and asserts each exit code -- a non-zero exit where the
# guide implies success, or a zero exit where it states a refusal, is a defect
# in the guide. transcript-diff.py then compares the output of every console
# block in README.md against what that run printed, normalising object ids,
# which is what keeps a transcript from drifting from the binary.
#
# The repository commands.sh builds is EXACTLY what the guide says a reader
# needs, and a section wanting more runs the commands the guide prints for it. A
# harness that quietly supplies a prerequisite the guide omits reports a guide
# nobody can follow as correct, which is worse than no harness at all: that is
# how `pitmaster push` came to be shown passing against a remote the guide never
# told anybody to create.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=${1:-$PWD}
PM=${2:-$ROOT/bin/pitmaster}
WORK=$ROOT/.readme-check
LOG=$WORK/readme.log

# A binary older than the sources checks this guide against code nobody is
# running. The halves fail differently and only one of them is loud: a stale
# binary whose output still matches reports a pass for code it never ran, and a
# documentation-only change cannot tell the two apart. Checked only when the
# caller let PM default, since naming a binary is how you ask for that one.
if [ $# -lt 2 ] && [ -x "$PM" ]; then
	newer=$(find "$ROOT" -name '*.go' -newer "$PM" -not -path "$WORK/*" -print -quit)
	[ -z "$newer" ] && [ "$ROOT/go.mod" -nt "$PM" ] && newer=$ROOT/go.mod
	if [ -n "$newer" ]; then
		echo "$0: $PM is older than $newer: run make build" >&2
		exit 1
	fi
fi

rm -rf "$WORK"
mkdir -p "$WORK"
"$HERE/commands.sh" "$PM" "$WORK" > "$LOG" 2>&1
rc=$?
tail -1 "$LOG"
if [ "$rc" != 0 ]; then
	grep -B4 '^!!' "$LOG"
	echo "$0: $rc commands exited other than README.md says they do; see $LOG" >&2
	exit 1
fi
# Not piped into tail: a pipeline's status is the LAST command's, so `... |
# tail -1 || exit 1` reported every drifted transcript as a pass -- the one
# failure this half exists to catch -- and swallowed the diff that named it.
DIFF=$WORK/transcripts.txt
if ! python3 -I "$HERE/transcript-diff.py" "$ROOT/README.md" "$LOG" > "$DIFF"; then
	cat "$DIFF" >&2
	echo "$0: README.md shows output the binary did not print; see $DIFF" >&2
	exit 1
fi
tail -1 "$DIFF"
