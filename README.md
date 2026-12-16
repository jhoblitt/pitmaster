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
pitmaster untag <id> <key> [<key> ...]   drop a label
pitmaster start <id>                start it, and print its brief
pitmaster stop <id> --reason R      give the claim up
pitmaster record <id> -f <file>     answer a criterion, and go on working
pitmaster record <id> --attest N=T  ... or one a command does not settle
pitmaster close <id> [-f <file>] [--attest N=T]
pitmaster retract <id> --reason R   withdraw an acceptance
pitmaster force <id> --overrides N --reason R
pitmaster show <id> [--spec | --output text]   print one task, read-only

The board and the record:
pitmaster init                      create the event log branch
pitmaster status [--tag k=v] [--group-by TAG] [--group G]
pitmaster status --output yaml [--tag k=v]   ... flat; a grouping is refused
pitmaster push                      publish the log to the remote
pitmaster sync --forge owner/repo --since <rfc3339>
pitmaster reconcile --forge owner/repo --since <rfc3339>
pitmaster check --body <file|-> [--author A] [--pr owner/repo#N]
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
`--actor` who the events record. A flag reads `PITMASTER_<FLAG>` from the
environment and a `--config` file too, in that order of precedence — except
`--on`, `--tag` and `--attest`, which are read off the command line and have no
environment or config form at all: the configuration reader renders a repeated
flag as `[a,b]` and reads it back as comma-separated values, and a comma is a
character a task id and an attestation may each hold, so a value that
round-tripped through it would be cut in two. A tag is narrower than either —
Kubernetes label semantics admit no comma in a key or a value — and `--tag` is
read the same way because one reader serves every repeated flag.

A **unit is a tag**, not a field: `status --group-by` groups the board by any
tag key, and `unit` is the one it groups by when nobody says. `status --tag
<key>=<value>`, repeatable and ANDed, narrows the board to the tasks carrying
those tags — which tasks are being asked about rather than how they are laid
out, so it applies to both renderings and the counts are the counts of what was
asked for. A dependency outside the selection is still named as what holds a
task: narrowing the board does not change the answer the log gives.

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
| `2` | the call was malformed, or the board will not take what it states: a verb or a flag that does not exist, a missing argument, a force naming neither a reason nor a refusal; a duplicate id, an edge to a task no definition declares or one that would close a cycle, a result naming a criterion the task does not declare, a tree the repository does not hold |
| `3` | pitmaster could not carry it out: no log on the branch, a commit on it pitmaster did not write, a ref that does not exist, git or gh failed |

**A board rejection is `2` and not `1`**, and the difference is what a `force`
is for. A gate's refusal is a judgment about where a task stands, which an
override may stand in for; a duplicate id, an edge to a task nothing declares,
a cycle, a result naming a criterion the task does not declare or a tree
nobody holds is a call stating something that is not so, and an override that
waved one of those through would record an exception to a fact.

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
than an update. An `add -f` file states one task's keys, or a list of them
under `tasks:`; a `criteria -f` file states the whole list under `criteria:`,
the same key a task carries its own under, so a block moves between the two
unedited. A list is validated whole and written whole — a defect on the
three-hundredth entry leaves nothing written, and the refusal names which
entry — and an unknown key is refused, because a misspelled key that was
silently ignored would leave a field empty and nobody would notice.

Each of the six takes `--reason`, and none of them requires it. The log carries
an actor and a reason per change where a plan file's diff carries neither, and
that is the whole argument for keeping a definition here; it is optional
because capture must not need a sentence, and a verb that demanded one would
collect `.`.

**`record` and `close -f` read one file**, and the two verbs differ only in
what they do when the last criterion is answered: `record` stops, `close`
accepts. So `close -f` is shorthand for recording the rest and accepting in one
act, and a close whose answers were all recorded as they happened carries
nothing at all.

```yaml
results:
  - criterion: gc-column
    tree: 9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc
    data:
      exit: 0
      tail: |
        ok  ./hack/olhsched  4.1s
```

The file names no task — the id on the command line is what says which, and a
`task:` key beside it is refused, naming the key and saying what to state
instead — and `--attest <criterion>=<text>` is the short form for one no
command settles.
`criterion` must name a criterion the task declares and `data` must say
something: a result may say anything, and it may not say nothing. Nothing in
pitmaster reads `data`, so `exit: 1` answers a criterion as surely as `exit: 0`
and what judges an answer is a person reading it. `show` reports that a
criterion was answered and the tree its answer named, and no more than that:
`data` is unbounded — a build's output tail, by the design's own example — so
printing it would make the verb a person reads most the one that can fill a
terminal, and the board holds only the latest answer where the question "why
was this accepted?" is answered by the whole series, which is the log's to
hold.

**A `tree` is optional and verified to resolve.** It is the one part of a
result pitmaster understands, and it is what makes "the tests passed"
falsifiable: a reader checks it out and runs the command again, where evidence
naming no tree is unfalsifiable. It cannot be required, a task with no code
having no tree, but a tree that is named must be an object id in full that this
repository holds — checked where the result is written, by both verbs, so that
a tree nobody can check out is refused on the day it is offered rather than at
a close four days later. An abbreviation is refused however well git resolves
it today: the log is permanent, and a prefix that is unambiguous now will not
stay so.

Recording the same criterion twice is **not** an error. An event is appended,
the later answer is the one the gate reads, and the earlier one stays in the
log: a criterion that failed on Monday and passed on Wednesday is a true
account of what happened, and erasing the Monday is what a log on a branch
exists to prevent.

**Neither verb takes a `--reason`**, as `start` does not. What either records
is the results, and prose about one belongs against the criterion it is about,
inside that result's data — which is exactly what `--attest` writes — rather
than loose beside them, where only somebody who knew to look would read it. The
verbs that do take one are the six that write what a task is, optionally, and
`stop`, `retract` and `force`, which require it.

**`force` records an override and does not act on it.** The start or close that
follows is an ordinary one that finds the refusal covered, and **there is no
`--force` flag on either** — keeping the two apart is what makes an exception a
line in the log that stands on its own rather than a modifier on another act.
The gate is named once: a refusal's own name begins with the gate that raised
it, `start:blocked:T-7` or `close:uncovered:scripts`, so quoting the refusal
says which. An override lapses on its own once the gate stops raising the
refusal it names, which is what keeps the hatch from becoming the route.

## Development

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/);
commitlint enforces this on every pull request. Every GitHub Action is pinned
to a commit SHA: run `pinact run` after editing a workflow and `actionlint`
before committing it. Where a `Makefile` is present, `make check` is the local gate,
`make tools` installs the pinned linter, and that pin lives in the `Makefile`.

## License

[Apache-2.0](LICENSE)
