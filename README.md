# pitmaster

[![ci](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml/badge.svg)](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/jhoblitt/pitmaster/badge)](https://scorecard.dev/viewer/?uri=github.com/jhoblitt/pitmaster)

pitmaster tracks task state in an append-only, content-addressed event log on a git ref. Status is folded from the log rather than stored, tasks form a dependency DAG, a task cannot be claimed until its prerequisites are released, and marking one done requires its acceptance obligations to have been checked. Overrides are possible and always recorded. It is meant to be driven both by a human at a terminal and by an agent, and it keeps no state of its own outside the repository it tracks.

## Install

none yet

## Usage

none yet

## Development

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/);
commitlint enforces this on every pull request. Every GitHub Action is pinned
to a commit SHA: run `pinact run` after editing a workflow and `actionlint`
before committing it. Where a `Makefile` is present, `make check` is the local gate,
`make tools` installs the pinned linter, and that pin lives in the `Makefile`.

## License

[Apache-2.0](LICENSE)
