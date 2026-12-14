# `.pitmaster.yml`: a repository's conventions

pitmaster knows nothing about any repository's conventions. Where task
definitions live, how a dependency declaration is written, and how a task id
is spelled are answers the **tracked repository** gives, in a file at its root
called `.pitmaster.yml`. The tool reads whatever that file declares; it has no
built-in format and no default location.

The file is read **from a git ref**, never from the working tree, for the same
reason definitions are: a working tree runs however many commits behind the
branch the rest of the tool is reasoning about, and a decision taken against a
stale tree is a wrong decision nothing reports.

A repository with no `.pitmaster.yml` is refused rather than loaded empty. A
load that found nothing would report nothing wrong, and that reads as success.

## A worked example

This is the first consumer's configuration, whose plans were written for human
readers long before any program read them:

```yaml
# Where definitions live, as path.Match patterns from the repository root.
plans:
  - docs/superpowers/plans/2026-10-13-phase-2/[A-Z]*.md

# Where criteria files live, one per task, named for the task's id.
criteria: docs/tasks/criteria

grammar:
  name: markdown-bold-field
  field: "Depends on:"
  id: '[A-Za-z]+-?[0-9]+[a-z]?'
```

With that file committed, a load reads every `[A-Z]*.md` under the phase-2
plan directory, takes each `### Task <id>: <title>` heading as a definition,
and reads each definition's `- **Depends on:** …` list item into blockers.

### Every key

| Key | Meaning |
|---|---|
| `plans` | A list of `path.Match` patterns, relative to the repository root. Required. |
| `criteria` | The directory holding criteria files. Optional: with no value, the repository keeps no criteria files and every task loads with none. |
| `nontask` | The reviewed record of the merges that were not task work, as a file from the repository root. Optional: with no value, the repository records none. |
| `grammar.name` | The dialect. `markdown-bold-field` is the only one implemented. |
| `grammar.field` | The field label a dependency declaration lives in, as written, colon included. |
| `grammar.id` | A regexp a task id matches **in full**. |

A key the tool does not know is an error, not a value ignored. A misspelled
`plan:` would otherwise leave `plans` empty, and the load that follows finds no
definitions and reports nothing wrong.

`plans` patterns are `path.Match`'s, so `*` stops at a slash and there is no
`**`. A directory of plans is named by listing it. A load that walked below a
pattern would parse files nobody meant it to.

## The `markdown-bold-field` dialect

### A definition is a heading

A heading is a definition when its text is an id and a title separated by a
colon, with at most one word of label before the id:

```markdown
### Task WP-22: the s3-tests selection in Go
```

The single-word label is what keeps a section heading out. `# Phase 2 unit T:
gate tooling` carries three words before the colon, so `T` is not read as a
task; `## Round 8: the plan after the cuts` is excluded because `8` does not
match the id pattern.

**A heading whose id `grammar.id` cannot spell is indistinguishable from
prose, and is skipped in silence.** That is the one way this dialect can lose a
definition, and it is why the pattern must spell every id the repository
uses — including the odd one out. A repository whose ids are `V32`, `BC-28d`
and `T-gate` needs a pattern matching all three, not just the first two.
Reconciliation, a later task, compares the definitions against the plan's
headings rather than trusting the count a load returns.

### A task's unit comes from its file

The unit is the definition file's base name up to its first hyphen:
`T-gate-tooling.md` is unit `T`, `WP-write-path.md` is unit `WP`.

The unit is therefore **where the definition lives, never the id's prefix**.
The first consumer defines `WP-22` inside its `T` unit file, so a unit derived
from the prefix is already wrong today.

### A dependency declaration

A declaration is a Markdown list item carrying the configured field:

```markdown
- **Depends on:** WP-8 to WP-11, WP-13. **PR:** one.
```

- The declaration **ends at the next bold field**. 254 of the first consumer's
  263 declarations carry another field after the dependency list, so a parser
  running to the end of the line reads the next field's prose as a dependency.
- **Continuation lines are joined first.** 92 of those 263 declarations wrap,
  and a parser reading one physical line sees part of each.
- The body is `nothing`, or `*`, or a list of ids separated by commas or by the
  word `and`.
- An id may be followed by `merged`, which asks for a `merged` release instead
  of the default `done`: the task's own follow-ups are then startable once its
  work has merged, without waiting for it to be accepted.
- `BC-3 to BC-7` is a range. It expands over the ids that **exist**, not over
  the integers, because the numbering has gaps and a task split after the range
  was written adds a lettered id — `BC-5a` — that arithmetic would miss. A
  range across two prefixes, a range that reads backwards, and a range over a
  lettered id are all refused.
- `*` means every task, and is carried through for the graph to expand.
- Every blocker a declaration produces holds the **claim**. A blocker holding
  acceptance is not written in this field.

### The rationale, and the one rule that makes discarding it safe

These declarations were written for people, and the reason a dependency exists
is the most useful thing on the line. So prose after the ids is discarded. It
starts at the first `;`, `:`, `(`, sentence break, or one of `which`, `whose`,
`since`, `because`, `so`, `as`, `for`, `after`, `once` — whichever comes first.

Discarding a tail can discard a real prerequisite. Measured over the first
consumer's 263 declarations, **35 name an id only in the rationale**:

```markdown
- **Depends on:** S16, which lands with S19.
```

Narrowing that to `S16` loses an edge, and a lost edge is worse than a line
somebody has to read, because **nothing downstream can tell it was dropped**.

So: **if the discarded tail names anything matching the id pattern that the
list before it does not already name, the declaration is flagged and no
blockers are taken from it.** The task is then held rather than released, and
the finding names the line for a human to settle. This rule is not a
convenience, and relaxing it to make a corpus parse is the one change this
dialect must not accept.

A tail that only repeats an id the list names is not flagged, and neither is
one naming an id a range already expanded to.

## Criteria files

A criteria file is `<criteria>/<id>.yml`: a YAML sequence, in the order a
recorded result's position refers to.

```yaml
- text: "make check is green"
  command: ["make", "check"]
- text: "the owner has read the diff"
```

`command` is the check that settles a criterion where a command can; a
criterion with no command is settled by a stated attestation instead.

A task with **no** criteria file loads fine and has no criteria. A criteria
file naming a task no definition declares is reported, because criteria
nothing reads are criteria no close will ever check. One that does not parse is
reported too, and the task loads with none — which leaves it short of what a
claim needs rather than quietly satisfied.

## The non-task record

A pull request binds itself to a task with a `Task:` trailer in its body, and
`Task: none (<category>)` is the recorded answer for the plan, registry,
process and dependency work that is not task work. `reconcile` reports every
merge after the adoption boundary that carries neither as `unattributed`, at
error severity, because work merging unrecorded is the failure the tool exists
to end.

Some of those merges can never carry a trailer. The first consumer merged
twelve during the conversion itself, before the pull-request check existed, and
adding a trailer to one of those bodies today would be ignored — correctly:
`sync` refuses to attribute a pull request whose body was edited after its
merge, because a trailer read later is evidence only of what a body claims now.

So the retroactive answer has its own reviewed channel, the file `nontask`
names, read at the ref like everything else:

```yaml
# docs/tasks/nontask.yml
- pr: jhoblitt/rgw-go#739
  merge_commit: 70cc2f66d0374a0b3d1fb2fd4bd72a41e9a3a7b6
  category: dependency
  reason: bumped golang.org/x/net to v0.64.0
```

| Key | Meaning |
|---|---|
| `pr` | The pull request as `owner/repo#number`, exactly one. Bare numbers collide across the repositories work lands in, and the pattern is anchored, so neither a range nor a glob can be written. |
| `merge_commit` | The full object name of the merge. It is what a reviewer reads the claim against — `git show` it, and the diff either does task work or it does not — and it is **compared** with the merge the forge reports. A row whose commit is not the pull request's excuses nothing. |
| `category` | The kind of work it was instead, in `Task: none`'s own vocabulary. Required, because a bare `none` is an error in the live channel. |
| `reason` | One line saying what the merge did, which is what the reviewer compares the diff against. |

Every defect in a row is an error and no row is skipped, as in the migration's
shipment table: the file is small, hand-written and reviewed, and a row that
does not say what it has to say is a refusal to run rather than a line in a
report. Every document of the file is read, so a `---` hides nothing.

A row answers for a pull request on **two** counts: the name says which pull
request, and the merge commit says which merge. Matching on the name alone
would make the one checkable part of a row decorative — the row would excuse
whatever that number turned out to have merged, including a re-merge or a head
nobody read.

What a row is otherwise checked against is the merges the reconciliation could
not attribute, and nothing else, which is what keeps the file from silencing
anything:

| Finding | What it means |
|---|---|
| `nontask` | A note: the merge is recorded as not task work, with the row's category and reason, and the forge agrees it merged as the row's commit. It is a note rather than silence for the reason `adopted` and `exempt` are — what a check is not checking has to be visible. |
| `unchecked` | An error: the row names the right pull request and the wrong merge, or the lookup cannot say what the pull request merged as. The merge somebody reviewed is not the merge the row accounts for, so the row excuses nothing and the `unattributed` error stands beside it. |
| `contradicted` | An error: the row says a merge was not task work and the board attributes it to a task. One of the two is wrong about merged work, so the row is refused and the attribution stands. |
| `unmatched` | An error: the row matches no unattributed merge, so it accounts for nothing. The number may be wrong, the merge may be from before adoption, or the board may already account for it without a row. |

## What a load reports

A load returns the definitions, a list of findings, and an error only when the
tree could not be read at all. Everything a repository's own data got wrong is
a finding:

| Finding | What it means |
|---|---|
| `flagged` | The declaration was read but not settled: its rationale names an id the list does not, or the definition carries no declaration at all. |
| `unparsed` | The declaration, or a criteria file, could not be read. |
| `unknown` | A prerequisite, a range endpoint, or a criteria file names an id no definition declares. |
| `duplicate` | Two definitions claim one id. The one in the earlier path is loaded, so a load is reproducible, and the other is reported. |

**`flagged` and `unparsed` both mean the blocker list is incomplete**, so a
task carrying either must never be reported startable. A load cannot say that
on the definition itself, so whatever derives startability reads the findings
beside the definitions.

An `unknown` prerequisite keeps its blocker. A blocker whose task has no
definition is unresolved, which holds the task; dropping it would release one
whose prerequisite nobody can find.

## Adding a dialect

A second dialect is a second implementation of the `Grammar` interface and an
entry in `NewGrammar`'s table. Nothing in the loader names a dialect: which
files are read, what a repeated id does, and where criteria come from are the
loader's, and how a file becomes definitions is the dialect's.
