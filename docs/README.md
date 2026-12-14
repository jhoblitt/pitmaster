# pitmaster's documents

`config.md` is the one document here that describes the tool as it is rather
than how it came to be: the format of `.pitmaster.yml`, the file a tracked
repository states its own conventions in. Start there to use pitmaster; the
two below are why it is built the way it is.

## The design documents

These two moved here from `jhoblitt/rgw-go`, where pitmaster was first
designed as a command inside that repository. The tool is its own project now,
so the documents that describe it live with it.

- **`design.md`** — the design, and its revision history. It is unusual in one
  respect worth knowing before reading: nine rounds of adversarial review and
  owner's rulings are recorded in it, in order, under headings named for their
  round. **Later text governs earlier**, and several early decisions are marked
  superseded where they are made. Reading it front to back without that in mind
  will give the wrong answer, because four premises failed and their
  replacements are further down — the last of them, round 9, the one every
  round before it shares: that a merged pull request owes the board a trailer.
  It does not, and nothing in the tool demands one.
- **`plan.md`** — the implementation plan. Its "Round 8: the plan after the
  cuts" table is the authority on which tasks survive; where a task's own text
  disagrees with that table, the table wins.

## Two things these documents still say that are no longer true of the code

- They were written against `hack/task/` paths inside rgw-go. The paths have
  been rewritten, but the argument in places still reads as though rgw-go and
  the tool are one repository.
- Their measurements are rgw-go's: 263 dependency lines, 216 parsing cleanly,
  35 flagged, 12 needing a human. Those are the acceptance tests for
  **rgw-go's** configuration, not properties of pitmaster, which knows no
  repository's conventions and reads both from a config file.
- Every round before the last argues about how much a check should demand of a
  pull request's body. Round 9 settles that it demands nothing, so the
  `unattributed` finding those rounds call the tool's whole reason no longer
  exists, and neither does the reviewed record of exceptions that was built to
  excuse it.

## Why rgw-go is still all over them

rgw-go is the first consumer and the reason the tool exists: its hand-kept
task tracking drifted to 32% compliance over nine days, and neither of the two
records it kept could reconstruct its own totals. The review rounds measured
that repository because it was the only real data available. A second consumer
would be the test of how much of this generalises.
