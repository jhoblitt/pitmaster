# pitmaster

[![ci](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml/badge.svg)](https://github.com/jhoblitt/pitmaster/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/jhoblitt/pitmaster/badge)](https://scorecard.dev/viewer/?uri=github.com/jhoblitt/pitmaster)

pitmaster records what happened to a task, and derives the rest. Everything about a task — its id, its title, its tags, what it depends on and the acceptance criteria that say what finishing it means — lives in an append-only, content-addressed event log on a branch of the repository the tasks belong to, and is written only by pitmaster's own verbs. Status is folded from that log rather than stored, a task cannot be started until every task it depends on is done, and accepting one requires an answer to each of its criteria. Overrides are possible and always recorded. It is meant to be driven both by a human at a terminal and by an agent, and it reads no repository's documentation: editing a plan file changes nothing pitmaster consults.

## Install

`make build` links `bin/pitmaster`. Run that binary rather than `go run`: a
build takes a slot in the host's build semaphore, so a status read behind
`go run` queues behind whatever is compiling.

## Usage

The verbs split by whether they are about one task, which is also the split in
what they take: an id, or nothing.

```
Working on a task:
pitmaster add <id> <title> [--tag k=v]   put a task on the board
pitmaster add -f <file>             ... or a file stating one task or many
pitmaster depend <id> --on <other>  make it wait for another, repeatable
pitmaster undepend <id> --on <other>   drop that edge
pitmaster criteria <id> --name N --text T [--command C]
pitmaster criteria <id> -f <file>   ... or the whole list, from a file
pitmaster tag <id> k=v [k=v ...]    label it
pitmaster untag <id> <key>          drop a label
pitmaster start <id>                start it, and print its brief
pitmaster stop <id> --reason R      give the claim up
pitmaster close <id> --evidence E   accept it against its criteria
pitmaster retract <id> --reason R   withdraw an acceptance
pitmaster force <start|close> <id> --reason R --overrides N
pitmaster show <id> [--spec]        print one task as YAML, read-only

The board and the record:
pitmaster init                      create the event log branch
pitmaster status [--output yaml] [--group-by TAG] [--group G]
pitmaster push                      publish the log to the remote
pitmaster sync --forge owner/repo   record what has merged
pitmaster reconcile --forge owner/repo
pitmaster check --body <file|->     judge one pull request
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

`--repo` is the repository, `--branch` the branch the log lives on, and
`--actor` who the events record. Every flag reads `PITMASTER_<FLAG>` from the
environment and a `--config` file too, in that order of precedence.

A **unit is a tag**, not a field: `status --group-by` groups the board by any
tag key, and `unit` is the one it groups by when nobody says.

**YAML in both directions, with the same key names going out as coming in.**
`--output` is the one flag that chooses a rendering, and it is `yaml` or
`text`; there is no JSON form. `show` emits YAML, because a task read back is
read by something; `status` renders for a person, because the flood bar is a
picture rather than data, and `--output yaml` is what a caller reads — every
task flat and in id order, carrying its own tags, so a caller groups them
whichever way it needs. A grouping asked for alongside it is refused rather
than ignored.

`show`'s output **does not round-trip**: it carries what the log derived as
well — the task's state, each dependency's state, and whether each criterion
has an answer — and a definition read back refuses an unknown key. `show --spec`
emits the settable subset, which does round-trip, and `--output text` prints
the brief a person reads, with whatever either gate refuses as things stand.
Every id in either rendering is the spelling the task was **defined** under,
never the one that was queried: `show t-9` answers about `T-9` and says `T-9`,
because an id that does not match the board's is a second apparent task to
anything keyed on ids.

`sync` and `reconcile` ask GitHub through `gh`, once per `--forge` repository
however many tasks they are asking about, and both work to a window `--since`
bounds. With none they refuse rather than read every merge the repository has
ever had for trailers that cannot name a task the board holds.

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

`reconcile` exits `1` on any finding at error severity **and** when the board
holds no task at all: finding nothing to check is not finding nothing wrong.

`add`, `depend`, `undepend`, `criteria`, `tag` and `untag` write what a task
is, each as its own recorded act. A `-f` file is input and not state: its
content is recorded and its path is not, so editing it afterwards changes
nothing and feeding the same `add` file again is a duplicate-id error rather
than an update. A list is validated whole and written whole — a defect on the
three-hundredth entry leaves nothing written, and the refusal names which
entry — and an unknown key is refused, because a misspelled key that was
silently ignored would leave a field empty and nobody would notice.

Each of the six takes `--reason`, and none of them requires it. The log carries
an actor and a reason per change where a plan file's diff carries neither, and
that is the whole argument for keeping a definition here; it is optional
because capture must not need a sentence, and a verb that demanded one would
collect `.`.

One verb the design names is not built yet: `record`, which answers one
acceptance criterion at a time. Until it lands, `close --evidence` is the only
thing that records a result.

## Development

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/);
commitlint enforces this on every pull request. Every GitHub Action is pinned
to a commit SHA: run `pinact run` after editing a workflow and `actionlint`
before committing it. Where a `Makefile` is present, `make check` is the local gate,
`make tools` installs the pinned linter, and that pin lives in the `Makefile`.

## License

[Apache-2.0](LICENSE)
