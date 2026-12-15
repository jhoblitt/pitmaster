# pitmaster

[![ci](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml/badge.svg)](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/jhoblitt/pitmaster/badge)](https://scorecard.dev/viewer/?uri=github.com/jhoblitt/pitmaster)

pitmaster tracks task state in an append-only, content-addressed event log on a git ref. Status is folded from the log rather than stored, tasks form a dependency DAG, a task cannot be claimed until its prerequisites are released, and marking one done requires its acceptance obligations to have been checked. Overrides are possible and always recorded. It is meant to be driven both by a human at a terminal and by an agent, and it keeps no state of its own outside the repository it tracks.

## Install

`make build` links `bin/pitmaster`. Run that binary rather than `go run`: a
build takes a slot in the host's build semaphore, so a status read behind
`go run` queues behind whatever is compiling.

## Usage

The repository whose tasks these are states its own conventions in a
`.pitmaster.yml` at its root — where its plan files live, how a dependency
declaration reads, how a task id is spelled. [`docs/config.md`](docs/config.md)
is that format. Without it pitmaster knows nothing about the repository, and
says so rather than loading nothing.

The verbs split by whether they are about one task, which is also the split in
what they take: an id, or nothing.

```
Working on a task:
pitmaster add <id> <title>          put a task on the board
pitmaster claim <id>                start it, and print its brief
pitmaster unclaim <id> --reason R   give the claim up
pitmaster close <id> --evidence E   accept it against its criteria
pitmaster retract <id> --reason R   withdraw an acceptance
pitmaster force <claim|close> <id> --reason R --overrides N
pitmaster show <id>                 print one task's brief, read-only

The board and the record:
pitmaster init                      create the event log branch
pitmaster status [--format json] [--audit] [--unit U]
pitmaster push                      publish the log to the remote
pitmaster sync --forge owner/repo   record what has merged
pitmaster reconcile --forge owner/repo
pitmaster check --body <file|-> [--base <ref>]   judge one pull request
```

`pitmaster init` creates the branch the log lives on, and is the only verb
that creates it. Every other verb opens it: an absent log and an empty one are
different facts, so a verb that created the log it could not find would turn
the first into the second, and a mistyped `--branch` into a second, empty
board beside the real one.

**The log is written only by pitmaster.** Every commit it makes to the branch
carries a `Pitmaster-Event` trailer naming the event that commit appended, and
pitmaster refuses to operate on a log whose commits do not. A write refuses
and appends nothing, `push` refuses and publishes nothing, and `status`
renders the board it could read, says which commit is not pitmaster's, and
exits `3` — someone repairing a log by hand needs to see what it holds. The
refusal names the commit, because the remedy is to reset the branch to the
last commit whose trailer is whole and then run the verb that records what the
hand-made commit was reaching for. **No flag waives it and `force` does not
cover it**: a force records its override as an event of its own, so it would
have to append to the very head it was excusing.

That check catches the hand that did not mean it — a `git commit` on the
branch, an event file edited in a worktree, a revert, a cherry-pick. It
catches nobody who means it: the trailer is one line of a program anybody can
read, and a forger copies it. pitmaster is not a security boundary, and this
does not make it one.

`--repo` is the repository, `--ref` the ref its definitions are read from
(`origin/main`), `--branch` the branch the log lives on, and `--actor` who the
events record. Every flag reads `PITMASTER_<FLAG>` from the environment and a
`--config` file too, in that order of precedence.

`sync` and `reconcile` ask GitHub through `gh`, once per `--forge` repository
however many tasks they are asking about, and both work to the **adoption
boundary**: the time before which the work was tracked by hand. That is the
whole of what it means. A log whose first event pins one -- the one-shot
importer wrote it, and that verb is gone -- needs no telling again; otherwise
`--since` says it, and with no boundary in either place both verbs refuse
rather than read every merge the repository has ever had for trailers that
cannot name a task the board holds.

`sync` fails closed. A pull request whose body was edited **after** it merged
mints no shipment — what the body claims now is not evidence of what it
claimed then, and a shipment releases every dependent waiting on that task
having merged — and neither does one the forge will not answer the question
about. An edit before the merge is the ordinary flow and ships.

A `Task: <id>` trailer is an **enrichment, never an obligation**. A pull
request that names no task is simply a pull request: several independent things
go on in one repository, and nothing here reports a merge that carries no
trailer, at any severity. What `check` and `reconcile` read is a trailer
somebody chose to write — one that does not parse, or one naming a task on no
board. A task is likewise completable with no pull request at all: `close`
judges a task's criteria and has never asked for a merge.

`check` judges one pull request and runs no repository-wide reconciliation.
With `--base <ref>` it also lints the dependency declarations the pull request
introduces, comparing its head against that merge base and reporting only the
difference.

**Exit codes are contract**, because a script has to tell an answer from a
mistake:

| Code | Meaning |
|---|---|
| `0` | it did what it was asked |
| `1` | refused: a gate said no, a reconciliation found the records and the repository disagreeing, or a check failed a pull request |
| `2` | the call was malformed: a verb or a flag that does not exist, a missing argument, a force naming neither a reason nor a refusal |
| `3` | pitmaster could not carry it out: no log on the branch, a commit on it pitmaster did not write, a ref that does not exist, git or gh failed |

`status` on a missing log exits `3` and prints nothing. An absent log and an
empty log are different facts, and a clean board printed for the first is the
most convincing lie this tool could tell. On a log it can read but will not
act on — a commit pitmaster did not write, an object it refuses — it prints
the board, prints the refusal, and still exits `3`: nothing automated may take
a board read around a refusal for a board read whole.

`reconcile` exits `1` on any finding at error severity **and** when it loaded
no definitions or found no headings at all: finding nothing to check is not
finding nothing wrong.

One verb the design names is not built yet: `graph`, whose exporter is a
deferred task.

## Development

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/);
commitlint enforces this on every pull request. Every GitHub Action is pinned
to a commit SHA: run `pinact run` after editing a workflow and `actionlint`
before committing it. Where a `Makefile` is present, `make check` is the local gate,
`make tools` installs the pinned linter, and that pin lives in the `Makefile`.

## License

[Apache-2.0](LICENSE)
