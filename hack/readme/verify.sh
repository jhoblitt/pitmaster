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
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=${1:-$PWD}
PM=${2:-$ROOT/bin/pitmaster}
WORK=$ROOT/.readme-check
LOG=$WORK/readme.log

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
python3 -I "$HERE/transcript-diff.py" "$ROOT/README.md" "$LOG" | tail -1 || exit 1
