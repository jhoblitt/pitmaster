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

```
pitmaster register <id> <title>     put a task on the board
pitmaster claim <id>                start it, and print its brief
pitmaster unclaim <id> --reason R   give the claim up
pitmaster close <id> --evidence E   accept it against its criteria
pitmaster retract <id> --reason R   withdraw an acceptance
pitmaster force <claim|close> <id> --reason R --overrides N
pitmaster status [--format json] [--audit] [--unit U]
pitmaster show <id>                 print one task's brief, read-only
pitmaster push                      publish the log to the remote
```

`--repo` is the repository, `--ref` the ref its definitions are read from
(`origin/main`), `--branch` the branch the log lives on, and `--actor` who the
events record. Every flag reads `PITMASTER_<FLAG>` from the environment and a
`--config` file too, in that order of precedence.

**Exit codes are contract**, because a script has to tell an answer from a
mistake:

| Code | Meaning |
|---|---|
| `0` | it did what it was asked |
| `1` | a gate refused: an unmet prerequisite, no criteria, a claim somebody else holds, evidence that does not answer the criteria |
| `2` | the call was malformed: a verb or a flag that does not exist, a missing argument, a force naming neither a reason nor a refusal |
| `3` | pitmaster could not carry it out: no log on the branch, a ref that does not exist, git failed |

`status` on a missing log exits `3` and prints nothing. An absent log and an
empty log are different facts, and a clean board printed for the first is the
most convincing lie this tool could tell.

Four verbs the design names are not built yet: `sync`, `check`, `reconcile`
and `migrate`.

## Development

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/);
commitlint enforces this on every pull request. Every GitHub Action is pinned
to a commit SHA: run `pinact run` after editing a workflow and `actionlint`
before committing it. Where a `Makefile` is present, `make check` is the local gate,
`make tools` installs the pinned linter, and that pin lives in the `Makefile`.

## License

[Apache-2.0](LICENSE)
