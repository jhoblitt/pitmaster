# pitmaster

pitmaster records what happened to a task, and derives the rest.

This document is the design. It describes the tool as designed, in one place,
and supersedes every earlier account of it. The chronology of how the design
was reached is in this repository's git history, not here.

## Intent

A task's state must be a record of a decision somebody made, never an
inference from something that happens to have happened.

The first consumer measured the alternative. Of the pull requests merged in
one window, 32% recorded no task at all, and the hand-kept file that was meant
to carry what had finished was three days stale on the day it was read. Work
that merged was not work that was accepted: a pull request can land a task's
code and leave its tests unwritten, its documentation absent, and its owner
unaware. Deriving "done" from "merged" makes the board a report about git
rather than a report about work.

So pitmaster stores the acts — a task was added, started, accepted, retracted
— and computes status from them. Nothing writes a status field.

## What pitmaster owns

**Everything about a task.** Its id, its title, its tags, what it depends on,
what it conflicts with, and the acceptance criteria that say what finishing it
means. All of it lives in pitmaster's own state and is written only by
pitmaster's own commands.

This is the property the tool exists for. A definition kept in a repository's
documentation is reviewable by whoever reads the diff, and writable by anyone
— including any agent with a file write, whose diff is often reviewed by the
same agent that wrote it. Reviewable is not controlled. If the rules a gate
checks against can be edited outside the gate, there is no gate: an agent that
cannot mark a task done without criteria can give itself criteria, and one
blocked by a dependency can delete it.

A repository's plan files keep their prose — behaviours, seams, citations,
reasoning, everything a person needs in order to do the work. They hold no
authority over what pitmaster consults.

## The shape of a task

| Field | Meaning |
| --- | --- |
| `id` | Unique, compared case-insensitively. `show t-9` finds `T-9`; a repository may not hold both. The defined spelling is what is echoed back. |
| `title` | Free text. Capitals allowed. |
| `tags` | `key: value` pairs, Kubernetes label semantics, any number. |
| `dependencies` | Task ids. Each must be **done** before this task may start. |
| `conflicts` | Task ids. None may be **in progress** while this task is. |
| `priority` | A whole number, a higher one more urgent, and 0 where nobody has set one. No gate reads it. |
| `criteria` | The **acceptance criteria**: what finishing the task means. Ordered; each has a **name**, its text, and an optional command. |

Status is not a field. It is the fold of the log.

**A dependency is one task id and nothing else.** An earlier design carried
two further dimensions — whether a dependency blocked starting or only
finishing, and whether it was satisfied when the other task merged or only
when it was accepted. Measured across the first consumer's 446 dependencies,
425 used the default pair, 21 used one variant, and **none** used the other
dimension at all. The case the variant existed for — a task that verifies
another, which cannot start until the task it verifies is accepted, which
cannot be accepted until it is verified — never arose, every one of those 21
parents having since been accepted. A deadlock in one task is cheaper to
settle with one recorded override than with a dimension on every dependency.

**A conflict is two tasks that may not be in progress together.** They change the
same code, and neither waits for the other: either may go first. A dependency
cannot say that. Declared one way it invents an order, and holds the second task
until the first is accepted where all it needs is for nobody to be working on the
first; declared both ways it is a cycle. Kept in prose — "not beside V28" — it is
a rule nothing enforces, read by whoever happens to open the file.

It is a fact about the pair, so it is symmetric: declared once, on either task,
it is held by both and dropped from either. It makes no order, so it closes no
cycle and is not walked for one, and it keeps neither task from being removed,
since nothing waits. And it is about work under way and nothing else: a task
that merged, was accepted or was given back holds nobody, and one a retraction
puts back in progress holds again. Nor does a conflict hold the start of merged
work. That start is how finished work is taken over to be accepted, and what it
changed has landed, whoever is working beside it. Whether it merged is asked of
the shipments in the log and not of the status, which a start moves on from
`shipped`.

**A priority is a number and nothing else**: no named levels, no scale to agree
on, and a negative one for what can wait behind everything nobody ranked. What
it is for is "What to start next", below.

**A unit is a tag**, not a field. In the first consumer a unit was read from
the plan file's *name*, so which unit a task belonged to depended on where
somebody filed its heading. `unit: T` is one tag among any others a repository
finds useful. The board filters on a tag with `--tag key=value`, repeatable
and ANDed, and groups by a tag's key with `--group-by key`.

**Acceptance criteria are named.** A result that refers to a criterion by
position means inserting one silently renumbers every reference already
recorded.

## State

The state is an append-only log of events on a branch of the repository the
tasks belong to. An event names the task, what happened, who did it, and why.

**A branch, not a bare ref.** Ruleset and push-protection coverage apply to
branches; a ref outside `refs/heads` is unprotected in ways that are easy to
discover too late.

**Content-addressed.** An event's id is the hash of a frozen canonical
rendering of its fields — not of the encoder's output, so that a change to
the encoding does not change an event's identity, and not including the
schema version, so that a version 1 event keeps its id when read by a version
2 binary. A field the rendering gained later is framed only by an event that
carries it, so every event written before it keeps its id too.

**Versioned by kind.** An event is written at the oldest schema version that
holds its kind, and a binary refuses an event newer than it understands. So a
board that uses a new kind is refused, with a message saying to rebuild, by a
binary that would otherwise have to guess what the kind did to the status; and a
board that does not is read by every binary that read it before. Stamping every
event with the newest version would lock an older copy out of a log that holds
nothing it cannot read.

So a binary from before conflicts reads every board that never declared one. From
the first conflict on it refuses the log and writes nothing to it, exit 3, naming
the versions and saying to rebuild; `status` and `history` print what they could
read before they say so, and that `status` can call ready a task the conflict
holds. Dropping the conflict does not bring the older binary back, because the
event that declared it stays in the log. The alternative is the older binary
starting the second of two tasks that may not overlap, with nothing to tell
anybody that it had.

A priority does the same from the first one set, and for a task added with one
it is an event of its own behind the task's, so that an `added` event stays one
every older binary reads.

**Ordered by position in the log, never by time.** An event carries no
timestamp field. Clocks disagree, and a log that sorts by them reorders
itself when one is wrong.

**Appended compare-and-swap.** A write names the tip it expected. A lost race
is not retried: the writer re-reads and decides again, because the decision it
made may no longer be the right one. A call that writes several events moves the
branch once, so no reader ever has some of them.

**Written only by pitmaster.** The log branch is not a place to push commits
by hand. pitmaster refuses to operate on a log whose head it did not write, so
that a hand-made commit is caught rather than silently trusted.

**Published and taken, never merged.** `push` publishes the branch and `pull`
takes it, both fast-forward only. A copy holding appends the remote does not
is not behind it but divergent: the log is a line of commits each appending one
event, so taking either tip would drop the other's events. A divergence is
therefore reported with nothing moved, and the answer is the one every lost
race gets — read the log and act again, against what it now says. There is no
verb that merges two logs, because there is no reading of two divergent lines
that is not somebody's judgment about which events to keep.

This is as far as a gate reaches. Two starts through one repository are ordered by
the compare-and-swap, so of two tasks that conflict, one starts and the other is
refused or loses the race and is refused when it reads again. Two clones that have
not exchanged logs cannot see each other: each starts one, both are right by the
board they hold, and it comes out as a divergence when the second of them pushes.
Nothing decided offline can do better, and `status` saying how fresh the copy is
is what there is to go by beforehand.

Because only `push` publishes, a copy can sit unpublished, unpulled or divergent
with nothing in the board saying so. `status` reports which of those this copy
is, every time it renders a board — "The freshness report", below.

`pull` exists rather than a line of `git fetch` in the guide for one reason
beyond the symmetry with `push`: the refspec follows `--branch`, so a board
kept on another branch is taken by the same command, and a reader never writes
`origin refs/heads/pitmaster-state:refs/heads/pitmaster-state` or learns what a
clone leaves behind. It fetches into the remote-tracking ref first, because
whether the remote's tip can be taken is a question about history that no local
git can answer about a commit this copy does not hold, and moves the branch by
the same compare-and-swap an append uses.

### The fold

Status is derived by folding the log in order. The fold is a total function of
(status, event kind): every pair is listed, and an unlisted pair is a
programming error that panics at startup rather than a silent default.

Statuses are `draft`, `blocked`, `ready`, `in_progress`, `shipped`, `done` and
`removed`. `shipped` is work that merged but that nobody has accepted — the state
the first consumer's measurement proved must exist. Whoever takes such a task up
to accept it and gives it back with `stop` puts it back there: it is still merged
and still unaccepted, and `ready` would offer it as work to do. `removed` is a
task nobody is going to do — "Taking a task off the board", below.

**A withdrawn acceptance is said until the task is accepted again**, with who
withdrew it and why. `show`, the brief, `stop` and `reconcile` carry it. The
status does not tell the two apart: merged work is `shipped` whether nobody has
got to it or somebody found it wanting, and whoever takes it up next needs to
know which, and what was wrong.

**`blocked` is a task another task holds**, whichever of the two ways: a
dependency that is not done, or a conflicting task that is in progress. What
`ready` promises is that a start would not be refused, so a task held only by a
conflict cannot be ready, and it did not get a state of its own. The states say
what somebody can do about a task, and here that is the same — look at the other
one. Which task it is, and which way it holds, is a reason beside the state:
`blocked_on` for the dependencies and `blocked_by_conflict` for the conflicts,
two keys because the first clears when the other task is done and the second as
soon as nobody is working on it.

**The fail-safe direction is explicit.** Where pitmaster cannot tell whether a
task may start, it holds the task. The cost of holding a task that was
startable is a question somebody answers; the cost of releasing one that was
not is the failure this design exists to prevent.

## The gates

A gate is a question asked at a moment, not a thing that is configured.

**The start gate** asks, when a task is to be started: is every dependency
done, is any task this one conflicts with in progress, and does the task have
acceptance criteria at all? A task with none is refused, because nobody has
written down what finishing it would mean.

**The acceptance gate** asks, when a task is to be closed: is anybody working
on it, and is every acceptance criterion answered?

**An answer covers its criterion until the acceptance given on it is
withdrawn.** A `retract` says that a judgment was wrong, and that judgment was
made on the answers the task had. If they went on counting, a bare `close` would
restore the withdrawn acceptance with nobody having looked again, and the log
would show an acceptance on evidence that somebody had just found wanting. So
the gate takes the answers recorded since the latest retraction and no others.
It takes them all back and not only the ones the reason is about, because a
reason is prose and pitmaster does not read it. A criterion left without an
answer is `uncovered:<criterion>`, the same fact as one that never had any, with
the same way past; the sentence beside the name says that there was an answer
once.

**`answered` means that the gate would take the answer, in every reading.** It
is false for such a criterion in `show`, which then names no tree for it either,
and the brief says that the last answer is from before the retraction. The
answers themselves stay in the log, for `history`.

**The gate is asked at the act and never of the log, so an acceptance in the log
settles what the retraction asked for.** A log may hold one made on the old
answers, by a pitmaster that took them. It stands: the task is done, what waits
for it may start, and those answers read as answered, as they did when the
acceptance was made on them. The exception is a criterion the acceptance was
forced past. That one was accepted without an answer, so it reads
`answered: false`, and its override goes on being reported. The next retraction
takes every answer back, as the first one did.

**A task that is already done is refused by all three verbs**, `start`, `record`
and `close`, as `accepted`. The acceptance stands until `retract` withdraws it,
so a second close would record a judgment over one nobody withdrew, and a
`record` would replace an answer the acceptance was judged on. A start would leave the task done and move its claim,
so that a later `retract` put the work back in progress under whoever typed the
start rather than under whoever did it. It is not
`unclaimed`, although nobody is working on a done task either: that one is
answered by starting the task, and this one is not.

**A task taken off the board is refused by the same three**, as `removed`.
Somebody decided that nobody will do it, so work on it contradicts that decision
rather than waiting on anything, and it is `restore` that withdraws the decision.
It is not `accepted`, whose way past is another verb, and it is not `unadded`:
the board knows what the task is.

**A result is recorded against work somebody is doing.** `record` asks that
first question at the earlier moment, so the two verbs differ only in what they
do when the last criterion is answered and not in whether a claim was required.

**Declaring a dependency asks one question of its own.** `depend` asks, when an
edge is to be written: has the task declaring it already begun its own work, and
is the task it would wait on unfinished? Such an edge is broken the moment it
exists — the task is already past the gate the edge would have held it at — and
before this it was accepted in silence and bit at the close, a long way from the
line that caused it. "Begun" is in progress, merged or accepted, the same
predicate a retraction's dependents are read with: each of those has passed a
gate the edge would now hold, and a task nobody has begun is simply held, which
is what a dependency is for.

**Declaring a conflict asks the same question about the other relation**, and
gives the same refusal, `violated`: are the two already in progress together? The
argument is the edge's. What is being declared is broken the moment it exists, and
the next to hear of it would be whoever merges second. The predicate is narrower,
because a conflict forbids less. Both have to be in progress; one that merged or
was accepted has done its part, and declaring the conflict then holds whichever of
the two is started next. `conflict --force` records that somebody knew, and takes
nothing from anybody: both stay in progress.

Each answers with named refusals — `blocked:V33`, `conflict:V28`, `incomplete`,
`unclaimed`, `accepted`, `removed`, `uncovered:scripts`, `violated:V33` — and the
name is what an override records.
**A refusal is named for the fact and not for the gate that saw it.** Two gates
asking one question raise one refusal with one name: whether a dependency is
done, whether anybody wrote down what finishing a task means, and whether
anybody is working on it are each one condition, asked at more than one moment.
The name used to begin with the verb somebody typed, which gave one fact two
names and made one judgment take two exceptions to record. Whether an override
of a name reaches a later act is a separate question with its own answer — "What
a waiver reaches", below. Each gate's own name is the one this section gives it,
and that is the name a message uses.

**`conflict` is not `blocked` under another subject.** The one waits for a task to
be done and the other for nobody to be working on it, so they are two facts, and a
reader who meets one does different work about it. Only the start gate raises it.
Acceptance is how a task stops being in progress, and a close held back by a
conflict would keep both of them there.

**Two of them can come to be in progress together with nobody having forced
it.** A retraction does it, being an act no gate stands in front of. It is not
refused for it: the judgment being withdrawn does not stand, whatever else is
under way. It names the tasks it left overlapping, as it names the dependents
that had already started, and which of them stops is for a person. The start of
merged work does it too. That is over with the close, where accepting the work
is all it was for, and where somebody has gone back to work on it the overlap is
a real one; nothing on the board tells the two apart, so a task taken up that
way holds the other as any task in progress does.

So the overlap is reported for as long as it lasts and not only by the act that
made it. Both rows and both documents name the other task, `in_progress_beside`,
forced or not, because it is where the two stand. `reconcile` reports the pair
where no override covers it. An override covers the overlap it was recorded for,
and that one is over when either task leaves off being in progress: a retraction
that brings the two together again is a second overlap, which nobody has decided
about.

## The escape hatch

**`--force <reason>` on the verb whose gate it waives.** It waives every refusal
standing in front of that act at that moment — bar the three nothing waives, below
— records each of them by name as an event of its own, and appends them with the
act under one compare-and-swap. The exception and the act it permitted land
together or not at all.

The reason is the flag's value, so a force always carries one. There is no way
to spell an override with no reason.

**It is one event per refusal waived, and the act's own event behind them.** A
close over two refusals is two `forced` events and then a `closed` event: four
commits, one compare-and-swap, one commit to one event throughout. Folding the
override into the act's own event would have made one event mean two things, and so
would a list of names on one event.

**A `--force` on an act the gate refused nothing about is an error.** There is
nothing to override, and a flag that recorded nothing while the act succeeded
would read as an override the log holds.

**A `--force` that would waive `unadded`, `accepted` or `removed` is refused.** An
override is an exception somebody means, and it lets through an act a gate is
holding up. So there has to be a judgment to take it to and an act for it to let
through, and each of these three leaves one of those missing. The refusal names
the way past.

`unadded` says the board holds no such task, so there is no judgment about it, no
state for an exception to stand on, and nothing coherent to except. The way past
is `add`, the one act that makes a task exist.

`accepted` says the task is done, so there is no act to let through: accepting it
again changes nothing about where it stands, and the log would carry a second set
of overrides and a second acceptance over one nobody withdrew; a result recorded
against it would leave the task accepted on an answer nobody judged. The way past
is `retract`, which withdraws the acceptance under a reason of its own, and after
which the task is worked and closed like any other.

`removed` says the task is off the board, so there is no act to let through
either: a start would claim work somebody recorded nobody will do, on a task no
total counts, and the log would carry an exception beside the decision it
contradicts with nothing withdrawing it. The way past is `restore`, which
withdraws the removal under a reason of its own.

Waiving `unadded` wrote the board a row for a task nobody added — claimed, counted in
the totals, no title, `forced_over: [unadded, incomplete]` — which a later `add`
of the same id folded to a draft without ever clearing the override mark, so a
task that was only ever a typo wore `!forced` for the life of the board. Only the
start gate could reach it: `close`, `record`, `depend` and `conflict` on a task the
board does not hold are refused as malformed before a gate is asked.

The act is refused whole, overrides and all: a force that may not record one of
its exceptions records none of them, as the exception and the act land together
or not at all. And it is the **gate's** refusal rather than a malformed call,
because the board's answer about the task is the one it gave before the flag was
typed; a flag that turned exit 1 into exit 2 for one unchanged board fact would
tell a script the call was wrong when what happened is that the board said no.

**Whether a refusal can be waived at all is answered once, by the kind**, beside
whether a waiver of it carries. The two are different questions about the same
kind — one asks whether there was ever anything to record, the other how far what
was recorded reaches — and reading them as one is what left `unadded` forceable.
Both answers are total over the kinds and checked when the program loads, for the
fold's reason: a kind nobody answered for would be a gate quietly waivable rather
than a status reported wrongly.

**It is spelled on the command and read from nowhere else** — not from the
environment, not from a config file, where every other value a verb reads may
come from any of the three. `PITMASTER_FORCE` exported in a shell would waive
every gate in front of every later command with nothing on any command line
saying so, which is the hatch becoming the route.

**An override lapses on its own** once the gate stops raising the refusal it
names. That is what keeps the hatch from becoming the route, and it is a report
rather than a revocation: nothing is removed from the log, and a task whose state
rests on an override carries `!forced` for ever. What lapsing reports is whether
the **condition** still holds, which is the audit question; whether a waiver
still reaches anything is the next section's.

**One over a fact only a start asks about has lapsed as soon as it is
recorded**, the start being appended with it: `conflict:<other>` and
`claimed:<who>`. The same name may come true again, with the other task in
progress for a reason of its own, and that is not the override standing. It is a
question nobody has answered yet, and a list of overrides that stand would say
somebody had.

### What a waiver reaches

A refusal having one name does not mean an override of it reaches every act that
raises it. Whether it does turns on what waiving it **settled**:

> **A waiver carries when it settled something about the work, which a later gate
> can only ask about again. It is asked again when it settled something about the
> moment one act was made in, which a later act does not share.**

**Forcing past a dependency settles something about the work**: that it goes ahead
without that task being done. The acceptance is of the same work, so a gate that
re-asked it would be the tool forgetting a decision somebody had already recorded
with a reason. `blocked:<on>` and `undeclared:<on>` therefore carry: a dependency
forced past at the start is one the acceptance finds covered, and an implementer
does not meet the identical sentence twice.

**Everything else is how things stood when somebody acted** — who was working on
what, how far the task had got — and both move between one act and the next. A gate
is there to look at where they are now. So `incomplete`, `unclaimed`,
`claimed:<who>`, `conflict:<other>`, `uncovered:<criterion>` and `violated:<on>`
are each asked again, and every act that meets one carries its own `--force`:

- Waiving "I may begin before anybody wrote down what finishing this means" is
  not waiving "accept this with nothing defining acceptance".
- Waiving "record a result against work nobody holds" is not waiving "accept
  work nobody did".
- An override of one agent's stale claim is not an override of the next agent's
  live one, which is what `claimed:<who>` naming its claimant is for.
- An override of a conflict is that the two may overlap this once. The only act
  that asks again is a later start, perhaps days on and by somebody else, with the
  other task in progress for a reason of its own. Whoever takes the work over makes
  that decision, and is not let into the same code in silence by an older one.
- An acceptance withdrawn and made again is a second judgment, and the
  expectation in between is that the criterion got an answer. An answer from
  before the withdrawal carries no further than the waiver does ("The gates").
- An edge removed and declared again is its own decision.

`unadded`, `accepted` and `removed` are not on that list, and not on the other one
either: no `--force` waives them at all, so there is no waiver to ask how far it reaches
("The escape hatch"). A name an older log recorded over `unadded` therefore carries
nothing, which is the honest answer — there is no act on a task that does not
exist for it to cover.

**The principle is written down here rather than the list, because the
mechanical version of it is what produced a hole.** Asking only "is it the same
fact" made every duplicated name carry, and a task with **no acceptance criteria
at all** then reached `done` in two commands — the start's own brief printing the
acceptance gate's refusal of `incomplete`, and the close then accepting it.
Nothing else stood in the way either: a task with no criteria raises no
`uncovered` for anything to catch. A tool that contradicts what it has just
printed is worse than one that refuses, and whoever touches this next needs the
reason rather than the rows. "Is it about another task" is mechanical in the same
way. It picks out the dependencies, and it also picks out a conflict, which is
about another task and is nothing but a fact about the moment.

**Which it is, is answered once, by the kind.** Never per verb: a waiver wider
for one verb than for another is the same defect in a second place. The answers
are total over the kinds and checked when the program loads, as the fold's tables
are, for the fold's reason doubled — a kind nobody answered for would not be a
status reported wrongly but a waiver silently wider than anybody decided.

**Every reading that lists an override says which it is.** The brief writes
`carries to every gate that asks`, `asked again at every gate` or, for a
criterion that only the acceptance asks about, `asked again at every close`
against each one, because a reader who cannot tell them apart is reading the
list the way the hole was read: a name among the overrides that stand, the same
name among a gate's refusals below it, and nothing saying which the next act
will honour.

**`violated` is additionally one that nothing standing could cover.** It names a
fact about the act of declaring an edge, which no reading of a board can raise:
no board says which edge somebody is about to write. So `depend --force` waives
`violated:<on>` and not the `blocked:<on>` the edge creates, and the acceptance
still waits for the dependency — which is the whole reason for declaring one. If
the two were one fact, a late-added dependency would gate nothing. `conflict
--force` is the same: it waives `violated:<other>`, and the next start of either
task meets `conflict:<other>`.

**Names recorded before the fact became the identity do not match.** A log
holding `start:blocked:D-1` carries a name no gate raises any more, so that
override stops covering anything and the way past is one `--force` recording the
fact under its current name. The break is accepted rather than read around: no
board has been converted, reading both forms would put two names for one fact
back inside the very comparison this removed, and the direction of the failure is
the fail-safe one — a gate refuses where it used to allow. The schema version
does not move, because the event's shape does not change; such a name still
decodes and still prints.

## Taking a task off the board

Plans change, and a task nobody is going to do is neither finished nor
unfinished work. Closing it counts it as accepted, which is the one thing this
tool exists not to say falsely, and leaving it counts it against the board for as
long as the board lasts. So `remove` records that nobody will do it, and why, and
`restore` withdraws that, each as one event with an actor and a reason.

**It erases nothing.** The log is append-only, and a removal is one more event in
it: the task, its results and its history all read as they did. What a removal
changes is what is counted. The task is in no total, no percentage, no bar and no
group, `graph` draws neither it nor an edge to it, and nothing may be started,
recorded or accepted on it. `status` says how many were removed, and `--detail`
says which and why, because a total that shrank with nothing on the board saying
so would be the silent answer this design keeps refusing to give.

**Only work nobody has begun can be removed.** A task in progress has a claim
that `stop` gives up first. One that was accepted happened, and taking it out of
the totals would hide it; an acceptance somebody no longer stands behind is
`retract`'s. One whose work merged happened too, and it has no way off the board
at all, because nothing un-ships. That is asked of the shipments in the log and
not of the task's status, which a later start moves on from `shipped` while the
merge stays as true as it was. None of these is a gate's refusal, so none has a
name and no `--force` reaches one, as with what `retract` refuses: each says that
what the event would record is not so.

**No live task depends on a removed one.** `remove` is refused while something on
the board depends on the task, `restore` while something the task depends on is
removed, and `depend` and `add` refuse an edge onto a removed task as a malformed
definition. Together the four keep it true whichever end moves. The other choice,
letting the removal release the dependents, would make "nobody will do this" read
as "this is done" to every task that was waiting on it, and that is a decision for
whoever drops the edge.

**A conflict does not hold a removal back**, on either side. Nothing waits on the
task, and one nobody will do is never in progress. The conflict stays as it was
declared, holds nobody while either is off the board, and is there when a
`restore` puts the task back.

**What the task is can still be said.** `tag`, `untag`, `criteria`, `depend`,
`undepend` and `unconflict` work on a removed task as on any other, because a
definition does not depend on where a task stands, and because dropping an edge
is one of the two ways past `restore`'s own refusal. `conflict` does not. A
dependency is refused only where the removed task is the one waited on. A
conflict has no such end, so it is refused where either of the two was removed,
whichever was named first.

**The fold answers for more than the verbs write.** It is total over every pair,
so a log written by something else may hold a removal of a task in progress or
done, and it folds to `removed`. The claimant goes with it, and so does the pin
on the criteria an acceptance was made against. A `restore` puts a task back
where its definition says, which is a task nobody holds and nobody has judged, so
either one kept would come back as an account of work that status denies.

## What to start next

`next` lists the tasks to start now, the first to start on top. It exists so
that nobody who drives pitmaster decides that from the board. An agent that
reads `status`, takes the ready tasks and picks one has put a second judgment on
top of the recorded one, with its own account of what is urgent and what may run
beside what, and two agents have two. Whoever has a free slot runs one command
and starts the first line.

**A task is listed where `start` would let it through**, and the two ask one
function, so neither can come to know something the other does not. An override
that carries is part of that: a task somebody forced past a dependency and then
stopped is listed, though the board calls it `blocked`, and its line says what
it is past. There is one exception. `start` also lets somebody take over work
that has merged, because that is how it comes to be accepted; there is nothing
in it for a free slot to do, and `next` leaves it out.

**The list can be started as a whole.** Two startable tasks can conflict, and
either may go first, but not both. The one that sorts first is listed. The other
is under the list with the task that keeps it off, since a task that is `ready`
and silently missing is one somebody goes looking for. So several agents can
each take a line of one list, and starting it a line at a time, asking again
after each, comes to the same tasks.

**The order is by priority, and among equals by which task the board got
first.** A file is read in the order it was written, so a plan nobody ranked is
worked through from its top.

**A task counts as the highest priority among itself and everything that waits
for it**, directly or through others. Somebody who marks a task urgent means the
work it takes, and that begins with what it waits for. Sorted by its own number
a prerequisite nobody ranked stands at 0, behind every task somebody ranked 1,
and the urgent task waits behind all of them. The alternative is to raise each
prerequisite by hand, and lower it again when the plan changes. A task that is
done or removed waits for nothing and passes nothing on. Both numbers are shown,
and whose the second is, because an order nobody can check is one an agent
overrules.

**To wait is to need another task done first**, and a dependency is not the only
way to. A task held by a conflict with work in progress waits for that work to
end, and the work cannot be accepted before what it waits for itself is done. So
that counts as urgent too. Left at its own number it would stand behind every
task somebody ranks above it, for as long as such tasks keep coming, and the
urgent one behind it. The work in progress takes no number from the task it
holds, being under way already. A conflict holds both ways, but which task waits
for which is read off what is in progress and never off the numbers, so no two
tasks outbid each other.

**The priority is recorded and the order is derived.** How much a task matters
is a judgment. It is made by somebody, for a reason, at a time, and nothing else
in the log implies it, so it is an event like any other. What the order comes to
is a fold of those judgments with the edges, the conflicts and what is in
progress, and it changes with every start and every close. Stored, it would be a
second record of all four, out of date by the next event.

**No gate reads a priority.** `start` takes a task of any priority. A gate
answers whether work may begin, and "something else matters more" is no reason
it may not: a person who starts the second line has a reason, and an override
recorded for it would be noise around the ones that matter.

**A tag narrows the list and not the judgment.** What conflicts with what, and
what a task inherits, are decided over the whole board. Two agents that each ask
for their own unit would otherwise be handed the two halves of a conflict.

**It names the merged work to accept.** That is never on the list, and a task
that waits for it is not either, so an urgent task whose prerequisite has merged
would otherwise be missing with nothing said, and whoever reads the list would
start the lesser work on it for as long as there was any. Nothing on the list
helps that task: taking the merged work up and accepting it does. So such work
is named under the list, with what waits for it, where that is more urgent than
all of the list or has nothing else to wait for. Other merged work is `status`'s
to list.

Not all of it can be accepted as it is, and the line says so. Where an
acceptance was withdrawn there is something to put right first. Where nobody
wrote the criteria, neither gate takes the work before they are written, and it
is named all the same, since a task waits for that. Work that has merged and
itself waits for a task that is not done is not named: what it waits for is what
has to be done.

What waits for what is worked out once for the whole board, so naming this work
costs in step with the board and nothing where no work has merged.

**It says why there is nothing.** An empty list exits 0, being an answer, and
names what holds the tasks nearest to a start: who is working on them, what they
wait for, or that nobody has written their criteria. One that waits on another
blocked task is left out, since what moves that one moves it.

**It ends with how fresh the board is**, for the reason `status` does ("The
freshness report"), and at the end, so that the first line is a task. It lists
nothing from a log that is not whole, where `status` renders what it could read:
that is a report, and this is acted on.

**A task gives way to a more urgent one it conflicts with**, on the list or not,
where nothing but conflicts keeps that one from starting. It may conflict with
work in progress, or with a task above it on the list, which counts as in
progress because the list is there to be started. Either way its turn comes when
that work ends, and a lesser task started meanwhile would hold it up in its
turn. So the lesser one is left out, under the list, with the task it gives way
to, and no task on the list is in the way of a more urgent one that is otherwise
free to start. The numbers compared are the ones the list sorts by. Of two
equals that could both start the first is listed, and otherwise neither gives
way, since nobody has said which matters more.

**A place is kept only for a turn that will come.** A task that also waits for a
dependency, or for its criteria, keeps nobody back: the end of a conflict does
not let it start. Nor does one that conflicts with work in progress which could
not be accepted with every criterion of it answered. There are two such kinds.

- It waits for a task that is not done, and no override lets it go ahead of that
  one. The other task may be the very one to be held back. It takes no override
  to get there: an acceptance is withdrawn under work begun on it, and the task
  is given back. Each would then wait for the other, and `next` would have
  nothing to start for good.
- It has no criteria, its start having been forced. It cannot be accepted until
  somebody writes them, and nothing says that anybody will.

**Giving way can cost a slot, and was chosen.** Where nothing else can start,
the list is empty and whoever asked is idle until the running work ends, though
there was a task to start. Along a chain of conflicts, each task less urgent
than the one before, only the first is started, though the third could run
beside it. Ten tasks in such a chain take ten rounds, each waiting for the one
before to end, where two would do if every other one were started at once. The
other way round the slot is filled and the urgent task waits for the lesser one
as well, and then for the next one like it that was started meanwhile, and
nothing on the board says that it is being passed over.

Like the rest of the list it is advice. `start` takes the lesser task with
nothing to force, since no gate reads a priority, and the brief of that task
names the one it holds up.

## The verbs

Working on a task: `add`, `start`, `stop`, `record`, `close`, `retract`,
`remove`, `restore`, `show`, `history`, `depend`, `undepend`, `conflict`,
`unconflict`, `prioritize`, `criteria`, `tag`, `untag`.

The board and the record: `init`, `status`, `next`, `graph`, `push`, `pull`,
`sync`, `reconcile`, `check`.

`init` creates the log branch, once and deliberately. No writing verb creates
it as a side effect: a write that creates what it cannot find turns a mistyped
branch name into a second, empty board beside the real one with nothing to say
so.

`add`, `depend`, `undepend`, `conflict`, `unconflict`, `prioritize`, `criteria`,
`tag` and `untag` write what a task is. Each refuses what it cannot accept: a
dependency on a task no definition declares or on one that was removed, a cycle,
a conflict of a task with itself or one the two already have, a duplicate id, a
criterion on a task that does not exist. None of those is forceable, because
what is wrong with a definition is not something an override should be able to
wave through. `depend` and `conflict` are the two of them that also ask a gate,
and the two questions are different: that the edge names a task the board holds
is what the edge IS, and that it arrives on work already begun is where the task
stands.

**Every verb that acts on a task names it as a positional argument**, and `-f`
supplies the rest. So `record T-9 -f results.yaml` and `close T-9 -f
results.yaml`, and the file carries no `task:` key. `add -f` is the one
exception and the reason is that it *creates*: its file names what it brings
into being, so the id is in the file rather than on the command line.

```
pitmaster depend     <id> --on <other>
pitmaster undepend   <id> --on <other>
pitmaster conflict   <id> --with <other>
pitmaster unconflict <id> --with <other>
pitmaster prioritize <id> --to <n>
pitmaster criteria   <id> --name <name> --text <text> [--command <cmd>]
pitmaster criteria   <id> -f criteria.yaml
pitmaster tag        <id> <key>=<value> [<key>=<value> ...]
pitmaster untag      <id> <key>
```

**There is no `force` verb.** An override is a waiver of what one act was
refused, so it is a flag on that act:

```
pitmaster start    <id> --force <why>
pitmaster close    <id> --force <why>
pitmaster record   <id> --force <why>
pitmaster depend   <id> --on <other> --force <why>
pitmaster conflict <id> --with <other> --force <why>
```

Those five are every verb a gate stands in front of, and no other verb takes it.
A verb that recorded the override and left somebody to run the act afterwards
made one judgment two commands, made the implementer name one refusal per
invocation where a gate raises several at once, and made the override a standing
grant issued before the act rather than a waiver recorded with it.

There is no `task` noun. The program is named for its one domain, so
`pitmaster task add` would say "task" twice, and it would lengthen the two
verbs a person types most to document a distinction learned once. If a second
noun ever arrives, this is worth revisiting.

## Errors, and disagreements

**A malformed input is an error.** The command that would have written it
exits non-zero and says why. There is no category of "finding" about data the
tool read and could not use, because the tool reads no data it did not write.

**A message names the verb somebody typed, and an event's kind is not one.** A
kind is past tense because it records what happened — `closed`, `recorded`,
`criteria_set` — so a sentence about what cannot happen needs the verb instead.
Rendering the kind where the verb belonged printed "so there is nothing to
closed". Which verb writes which kind is answered once, by the kind, as the
fold's tables are, and the kind no verb of its own writes is `forced`: `--force`
is a flag on the act it permitted, so naming a `force` verb would send a reader
to a command this tool removed.

**A disagreement is not an error.** `reconcile` compares the log against the
forge and reports where two sources disagree about the world: a merged pull
request whose trailer names a task the board does not hold or one that was
removed, a task recorded shipped, work merged and unaccepted. It reports too
where the log alone holds something nobody has decided about, such as two
conflicting tasks in progress together. None of that is
malformed; it is two records of reality differing, and it wants a person rather
than a fix.

**A pull request need not be task work.** Most changes to a repository are not
anybody's scheduled task — a typo fix, a dependency bump, somebody's one-off —
and reporting them is a tax on all unrelated work. A pull request that names no
task produces nothing at all. Where a trailer *is* present, the task it names
must be one the board holds and must have been started. One that was removed is
reported as one the board does not hold is, and says so. `sync` records nothing
for it and carries on: a trailer is written by whoever opened the pull request,
and no trailer may stop the shipments behind it from being recorded.

**A task need not merge anything.** Reconfiguring a repository's settings or
updating kernel command-line flags completes without a pull request, and
nothing about a close consults a merge.

## Input and output

YAML in both directions, with the same key names going out as coming in.

```yaml
id: T-9
title: the schedule harness's parts-retired check, made real or withdrawn
tags:
  unit: T
  area: tooling
dependencies: [V33]
conflicts: [V28]
criteria:
  - name: gc-column
    text: the GC column sums the 32 shards and the verdict function reads it
    command: go test ./hack/olhsched/testdata -run TestV33Adv
  - name: withdrawn
    text: if the check is withdrawn instead, README.md says so
```

`pitmaster add -f tasks.yaml` reads one task, or a list of them under `tasks:`.
**A list is validated whole and written whole**: a defect on the
three-hundredth line leaves nothing written, rather than two hundred and
ninety-nine tasks and no way to tell which. That list is how a planning session
adds forty tasks at once — it still writes a file, and pitmaster is still the
only thing that writes state.

**The order of a file means nothing.** A task in it may depend on, or conflict
with, any task the board holds or the file states, before it or after. What waits
on what is the graph's to say, and a file that had to be sorted by hand would be
asking its author for an answer it already contains. So the edges of a file are
judged against the board the whole of it would leave, and a loop inside it is
refused as the cycle it is, naming its tasks. An id that is on neither is refused
by the entry that names it.

The log holds the tasks in the order the file states them, and so it can hold one
before the task it waits on. Three things make that sound:

- **No reader has the one without the other.** The batch moves the branch once
  ("State"), and a push or a pull moves it to where a batch ended.
- **The fold asks nothing on the way.** It resolves what waits on what when every
  event is in, and it always has, so an older pitmaster reads such a log as it
  reads any other. It is only *writing* one that it refuses.
- **A log cut short holds more and releases nothing.** Somebody who moves the
  branch by hand into the middle of a batch is left with a task that waits on an
  id the board does not hold, which is `undeclared` and never starts, and with
  every conflict between the tasks that are there.

Sorting the batch so that a prerequisite is always written first would buy nothing
over that, and would lose the order somebody planned in.

**A file may be several YAML documents**, separated by `---`, each one task or a
`tasks:` list, and all of them together are one load. It is how the `show --spec`
output of several tasks becomes one file with nothing indented by hand. An empty
document is nothing, so a `---` in front of the first or behind the last costs
nothing. A file of criteria or of results is one list about one task, and a second
document there is refused rather than skipped.

**The content is recorded, never the path.** Nothing stores where a file was.
Editing or deleting it afterwards changes nothing, and re-running it is a
duplicate-id error rather than an update; an update is `depend`, `conflict`,
`criteria` or `tag`, each its own recorded act.

**A conflict in a file is written as an event of its own**, the one the
`conflict` verb writes. It is a fact about two tasks and so belongs to neither
one's origin, and an `added` event that carried it would be one an older binary
could not read. It is written ahead of the task that states it, and so ahead of
one of its two tasks at least, which is what puts it in any part of the log that
has them both. Stated on both tasks of the pair it is one conflict and written
once, because each task's `show --spec` states it, and the two fed back together
have to say what the board said.

**An unknown key is refused**, for the reason a configuration reader refuses
one: a misspelled key that is silently ignored leaves a field empty and nobody
notices. **So is a key one mapping states twice**, in every file a verb reads.
Two lists of tasks joined end to end are a mapping with two `tasks:` keys, and
taking either would drop the other's tasks in silence.

`show` emits YAML, including derived fields — `state`, the state of each
dependency and each conflict, and each criterion's `obligation` — which `add`
will not accept, so the output does not round-trip. `show --spec` emits the
settable subset. `status` renders the board for a person, with `--output yaml`
for a caller. On its own it prints the summary — how much is accepted and where
the rest stands, how fresh the board is, a row for every group, and the work
that merged and stands unaccepted — and `--detail` adds a line for
every task: those are the part that grows with the board, and the summary is
what a person runs it for. The YAML carries every task either way, one that was
removed included, whose state says so and which `totals` counts under `removed`
alone.

A group's row is a cell for every task, drawn with the mark of the task's
state, and the marks differ in shape so that a row reads the same wherever it
is pasted. A row has a fixed number of cells and never the terminal's width:
the board is the same board piped, pasted or printed, and a guide can show it.
Where a group holds more tasks than a row has cells, every group is drawn at
one coarser scale, a whole number of tasks to the cell, so that the groups
still compare by length and the picture moves only when a group outgrows the
row; a state that holds a task keeps a cell at any scale, because one blocked
task in a hundred is the cell a reader is looking for.

Color is a preference and never a vocabulary. Where a terminal draws the board
each state's mark has a color of its own, and a color says nothing its mark
does not, so no reading of the board depends on one. Left to itself `status`
colors a board written to a terminal and no other, with `NO_COLOR` honored;
`--color` says always or never outright.

**`history` is the one reading that is not folded.** Every other rendering
answers where a task stands, which is what a gate decides against, and the fold
keeps the latest answer per criterion. This reports the events: who acted, in
what order, with what reason, and what the evidence said — the account that is
the whole reason state lives in an append-only log rather than in a file, since
an event carries an actor and a reason per change and a file's diff carries
neither. It takes a task id or none, which is every task's events in one list. An
event that declares or drops a conflict is about both of its tasks and is in the
account of each, naming the one it was typed on.

It is also where a result's `data` is read. `show` carries what kind of
obligation a criterion is, whether it is answered and the tree the answer named,
not the answer itself: `data` is unbounded and never interpreted, so the verb a
person reads constantly does not print it, and the verb asked for it does. There
are no times in it — the log is ordered by position and carries no clock — and
each entry names the event whose id the commit that appended it carries, which
is what dates one.

`--output` is the one flag that chooses a rendering, with `yaml` and `text` as
its values. There is no JSON form: YAML is what a caller gets, and a consumer
that wants JSON has a one-line conversion.

### The freshness report

**`status` says how fresh the board is, in both renderings and on every board.**
A board is a branch, and a copy of a branch can be behind another copy, ahead of
it, or divergent from it, with nothing in the rows saying which — so a reader
who opens one assumes it is current. That is the failure this tool was built
over, in the shape it keeps coming back in: the hand-kept file was three days
stale on the day it was read. It is compounded by only `push` publishing, which
is deliberate — a write that published itself would reach the network inside
every gate — so a board written in a clone stays in that clone until somebody
remembers, and a reader of another copy sees a stale board with no sign of it.
The report is the only thing that surfaces this.

**It reports against the remote-tracking ref, and says so in those words.** The
report is read from `refs/remotes/origin/<branch>`, which git moves on every
fetch and on every successful push. That is not what origin holds; it is what
this copy last **heard** origin held, and every line that makes a claim about
origin's content says "as this copy last heard" before it makes the claim. A lag
against the tip origin holds right now would take a fetch, and no network is
required to read state: the verb a person runs most would then need credentials
and would fail where there is no remote in reach. A report that is itself
silently stale is worse than none, so the qualifier is on the line rather than
in a footnote.

**It reports against one read, not two.** The tip it answers about is the tip
the read it accompanies was made against, never a second resolution of the ref.
Many agents append to one branch — that is what the compare-and-swap at the tip
is for — so re-reading here would describe a world the rows beside it were not
folded from, and the commit the guide tells a caller to act on would name one
the board does not hold.

Six answers, a frozen set: no origin is configured, nothing has been heard from
one, in step, events this copy has not published, events the heard origin held
that this copy has not taken, and diverged. The last three carry counts, and the
count is of **events**: the branch's first commit appends none, so counting
commits would report a genesis as an event. **The answer comes from the
history and never from the counts.** Two logs that share no commit — the fork
the next paragraphs describe — hold none of each other's history, so the counts
read exactly like a copy that is merely behind, and calling two
unrelated boards one board is the one answer this must never give. Where every
exclusive commit on both sides appends none, the line says the two share no
commit rather than printing a drift of nothing.

**One branch is one board, and the fork is between repositories.** `init` in a
repository whose branch already holds a log says so and changes nothing, as
`git init` does, so no branch ever carries two overlapping boards. The fork is
two repositories, each with one board on a branch of that name, holding chains
that share no commit: what `init` would make in a clone whose origin holds a
board, where `pull` is the verb. From then on `push` and `pull` both exit 3, and
no verb merges them.

**`init` refuses where the clone can already see a board.** A clone holds
`refs/remotes/origin/<branch>` before anything is typed, since cloning fetched
it, so where that ref exists and the branch does not, `init` creates nothing,
says to run `pull`, and exits 1. It is a refusal and not a failure to look: the
question was answered, and the answer is no. The ref follows `--branch`, as
`pull` does. No flag overrides it, because a second board in a clone that sees
the first is one nobody can publish. Every other verb that finds no log there
still exits 3, there being nothing to read, and names `pull` where it would
otherwise name `init`.

**It is a local check, and it knows what this copy last heard.** That is the ref
the freshness report reads, for the same reason: creating a board needs no
network. So a board published since this copy last fetched is not seen, and an
`init` there still makes the fork, which the freshness report names after the
next fetch. The other way round, a tracking ref for a branch origin has since
deleted refuses an `init` that would have been right; `pull` then says origin
holds no such branch, and `git fetch --prune` drops the ref.

**A coincidence sometimes hides it.** The genesis is one commit over the empty
tree with a fixed message and a fixed identity, so its date is the only field
that varies; two `init`s in the same clock second are the same object, and
those two boards share a root and reconcile. A second apart they do not. The
answer above holds either way — two unrelated boards are never called one
board — but whether the fork happened at all is decided by a wall clock in a
log whose order carries none, which makes it intermittent rather than rare. A
coincidence is not a safeguard, which is why the refusal is in `init` and the
date is left alone.

**A commit pitmaster did not write is counted as an event, and the two sides
are not alike.** On this copy's side the board carries the refusal naming it,
because a read walks this copy's branch. On origin's side nothing here has read
it: a read walks the log branch and never the tracking ref, so such a commit is
counted as an untaken event, the board exits zero, and the line says `pull`
takes them — which it does. That is `pull`'s own shape rather than a hole in it:
it takes what it is given, and the read that follows refuses what it took,
naming the commit to undo. The board advising the pull cannot name it. Reading
the trailers of what origin holds would be a second walk of a second chain on
every board, to pre-empt a refusal the next read makes anyway.

The count of events is also the count of events that **decoded**. A log that is
not whole loses a refused object from its events while the commit stays on the
branch, so on such a board the count understates the log — which the refusal
beside it is what says, and a position in it is a position in what decoded
rather than an offset into `git log`.

**What `sync` cannot be asked, and is not.** `sync` runs on a timer and on a
merge notification, and the age of its last run is not in the log and cannot be.
An event carries no timestamp, and a `sync` that found nothing new wrote nothing
at all — so even the position of sync's last *write* is not the position of its
last *run*. What the log has is a position, and a shipment is sync's own act,
`shipped` being the one kind it writes and the only writer of that kind. So the
report says how many shipments the log holds and where the last of them sits —
"3 shipments, the last at event 19 of 23" — and it never says an age. Dating one
is `git log` on the log branch, as it is for every other event.

**It always prints.** A line that appears only on drift is a line nobody has
ever seen when it finally matters, and its absence would have to be read as "in
step" — which is the silent assumption the report exists to remove, an absent
line being indistinguishable from an older binary or a defect. It is also the
case that matters most: "in step" is a claim about a cache, and only a line that
prints can say so. This is the rule the board already follows twice — a group
with no tasks gets a row, and every count is written even when it is zero.

**`--output yaml` carries it, and a caller needs it more than a person does.** A
person who doubts a board runs `pull` and looks again; a program deciding
whether to act on one has only the document in front of it. The YAML carries the
answer as a frozen word rather than the sentence the terminal reads, so a caller
branches on a value, and it carries the commit this copy last heard origin was
at, which is the one part of the caveat a caller can act on.

**Narrowing the board does not narrow this.** `--tag` says which tasks are being
asked about; how fresh the log behind them is, is not a property of any task on
it. So the report counts the whole log where the totals count what was asked
about.

### The graph

`graph` writes the dependency graph for something else to draw. It is the one
reading that answers what waits on what: the board reports what holds each task
a row at a time, `show` goes one edge deep from one task, and a reader
assembling a chain out of either is doing by hand what a renderer does in a
second.

**It is folded from the log, like every other reading.** Nothing parses
anything, and nothing in the repository's files is read: the edges are the
dependencies `depend` and `undepend` wrote. An earlier design read them out of
plan files and this rendering replaced a generator that drew them from there;
both are gone with the premise. The document it writes still holds no authority
over anything — a generated graph is a picture, and editing one changes nothing
pitmaster consults.

**One arrow, because there is one dependency.** An earlier design carried
two further dimensions on a dependency and asked for their edges to be visually
distinct; the dimensions were measured out of existence and the distinction went
with them.

**A conflict is a broken line with no arrow**, drawn once for the pair. An arrow
says which goes first, and here neither does, so a conflict drawn as one would be
read as a dependency by everybody who did not look twice. In DOT it is kept out of
the ranking for the same reason, since that layout says "waits on" by putting one
task above another. A comment counts the conflicts and says what the line means,
in a document that holds one and no other.

**`--language`, not `--output`, with `mermaid` and `dot` as its values.**
`yaml` and `text` are two renderings of one document; Mermaid and DOT are two
languages, each with its own grammar and its own renderer, and neither is a
reading of the board a caller parses. A flag whose values are not alternatives
of one kind is a flag that will be given the wrong value. It is also one
environment key: every rendering verb reads `PITMASTER_OUTPUT`, and a caller
that set it once — which the advice to parse YAML encourages — would be
choosing this verb's language by accident. `mermaid` is the default because it
draws in any Markdown viewer with nothing installed, and DOT needs Graphviz.

**A node carries the task's state as a word.** An edge is not readable without
one: an edge out of a task that is `done` holds nothing, and a reader who opens
a dependency graph is asking what can be started next. The word is the board's
own — the same string `status` prints — so this is not a second place state is
spelled but a second place the one spelling is printed.

**A node carries nothing a person wrote.** The id and the state are
constrained: the decoder refuses an id that is not printable, and a status is
one of a frozen set. A title, a criterion's text and a reason are free-form,
and a graph language whose labels render as HTML is not where a value somebody
else wrote belongs. The task id does not reach the node-id position either,
since an id may hold a quote or a bracket and neither language's node-id
position escapes reliably; the nodes are numbered and the id is in the label.

**One escaper per language, applied where the value is emitted.** pitmaster
writes four languages — a terminal, YAML, Mermaid and DOT — and a value that is
safe in one is a payload in the next. Neutralising what a *terminal* acts on
says nothing about what a diagram language acts on: Mermaid reads `%%` as a
comment and `%%{…}%%` as a directive to whatever renders the diagram, and
`#NN;` as an entity code, where DOT reads none of those and reads backslash
sequences instead. So each language has its own escaper, no escaper serves two,
and an id reaching a label passes the terminal's bound first — a cut made after
escaping could halve an escape — and then its own language's. A comment is not a
fifth case but an exception: what a comment may hold is a question about comment
syntax rather than about labels, and an escaped value inside one that nothing
renders is unreadable prose, so a comment carries only this program's own bytes.
That is why a cycle is named by its nodes' refs and not by their ids.

**A cycle is drawn as it stands, and named in a comment.** Writing an edge that
closes a loop is refused, so a loop reaches a board only through a log written
by something else, and the fold then holds every task in it rather than
failing: a board pitmaster will not render is a board nobody can repair. The
rendering where a loop is visible is this one, and the comment reaches a reader
who has the document and not the picture.

**A log that is not whole is refused outright**, where `status` prints the
board it could read. A graph's whole content is its edges, and an event that
would not decode can leave a node drawn and false — waiting on nothing, or
startable — with nothing in the picture to say so. A board missing a row still
shows rows that are each true.

## What a close records

```yaml
results:
  - criterion: gc-column
    tree: 9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc
    data:
      exit: 0
      tail: |
        ok  github.com/jhoblitt/rgw-go/hack/olhsched/testdata  4.1s
  - criterion: withdrawn
    data:
      attest: not withdrawn; the check was made real
  - criterion: scripts
    tree: 9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc
    data:
      exit: 0
```

The nesting puts what pitmaster **understands** on different lines from what
it merely **stores**.

- **`criterion`** is required and must name a criterion the task declares.
- **`tree`** is optional, and **verified to resolve** in the repository when
  present. It cannot be required: a task with no code has no tree, and forcing
  one would mean an empty field or a lie. When present, "the tests passed" has
  a referent somebody can check out and re-run. Evidence naming no tree is
  unfalsifiable.
- **`data`** is required, non-empty, and never interpreted. A result may say
  anything; it may not say nothing.

The file names no task, and a `task:` key is refused rather than taken. The id
is the positional argument, as it is for every verb that acts on one; the two
could disagree, and a file that silently decided which task a result answered
would be the one input nobody reads twice.

The command is not echoed back: the criterion's name identifies it, the
definition holds it, and a criterion may not change after a close without a
retraction first, so there is no drift to capture.

### Answering one criterion at a time

A result is recorded when it happens, not assembled at the end. `record`
writes results for a task that stays in progress:

```yaml
# gc-column.yaml
results:
  - criterion: gc-column
    tree: 9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc
    data:
      exit: 0
      tail: |
        ok  github.com/jhoblitt/rgw-go/hack/olhsched/testdata  4.1s
```

```console
$ pitmaster record T-9 -f gc-column.yaml
recorded 1 result for T-9: gc-column

$ pitmaster show t-9
id: T-9
title: the schedule harness's parts-retired check, made real or withdrawn
state: in_progress
tags:
  area: tooling
  unit: T
dependencies:
  - id: V33
    state: done
criteria:
  - name: gc-column
    text: the GC column sums the 32 shards and the verdict function reads it
    command: go test ./hack/olhsched/testdata -run TestV33Adv
    obligation: command
    answered: true
    tree: 9a1f7b546f80fb79e59b7e1f5cbba1bc11bb36dc
  - name: scripts
    text: verdicts.sh, summ.sh and verdict-diff.py read the new line format
    command: bash hack/olhsched/verdicts.sh --check
    obligation: command
    answered: false
  - name: withdrawn
    text: if the check is withdrawn instead, README.md says so
    obligation: judgment
    answered: false
claimant: the implementer
defined: true
```

The file is the same shape `close` reads, and both are refused on a task
nobody is working on, so the two verbs differ only in what they do when the
last criterion is answered: `record` stops, `close` accepts.

```console
$ pitmaster close t-9
pitmaster: the gate refused: the acceptance gate refuses T-9: nothing answers the criterion "scripts" of T-9: verdicts.sh, summ.sh and verdict-diff.py read th… (uncovered:scripts); nothing answers the criterion "withdrawn" of T-9: if the check is withdrawn instead, README.md s… (uncovered:withdrawn)
```

Every refusal carries the name a `--force` records it under, and a criterion's
text is cut where a message stops being readable on a screen.

`close -f` is therefore shorthand for recording the rest and accepting in one
act. Recording the same criterion twice is **not** an error: an event is
appended, the later answer is the one the gate reads, and the earlier one stays
in the log — a criterion that failed on Monday and passed on Wednesday is a
true account of what happened, and erasing the Monday is what a log on a
branch exists to prevent. After a `retract` every criterion is answered anew
("The gates").

Why record at all rather than wait: a result assembled at close time is a
claim about runs whose output nobody still has, against trees that have since
moved. Recorded when it happens, it names the tree it actually ran against.

### Demonstrated, or asserted

Two answered criteria can be identical in every word a reading of them prints
and still be two different things: one settled by a command somebody ran, one
settled by somebody's own eye. The whole acceptance model rests on a person
reading `show` before accepting, so a reader who cannot tell those apart is
reading the one document the model depends on with the distinction already lost.

**What the definition says is structural, and that is what `show` carries.** A
criterion either names a command or does not, and one that names none can only
ever be settled by somebody's judgment. So every criterion `show` emits carries
`obligation`, a frozen word: `command` or `judgment`. It is derived from the
definition and from nothing else, so an answer arriving does not move it, and it
is written for every criterion — a reader left to work the kind out from a
`command` key is reading an absence, which is the thing nobody notices.

**Whether a command-settled criterion's answer carries that command's outcome is
not knowable, and is not reported.** What a run would say sits in `data`, which
is free-form by explicit decision and which `show` does not emit; `exit`, `tail`
and `attest` are no more privileged than any other key, and reading one would
invent a distinction the tool cannot make — a file written by hand carries
`attest` as readily as a runner does, and a wrapper that ran nothing can write
`exit: 0`. A tree does not separate them either: a hand check against code
legitimately names one, which is the reason the file form exists at all.

So the tool surfaces less, honestly. `show --output text` says outright that
pitmaster ran no command, wherever the task declares one a command could settle,
and names the verb that prints the evidence; `history` is where that evidence is
read, as it is for everything else inside `data`. The YAML carries the word and
no prose: a caller branches on a value and reads `history --output yaml` for the
rest.

**What the write knows, and only the write.** `record` and `close` know one
thing no later reading can recover: an answer arrived through the `--attest`
flag. That is a fact about the invocation rather than a key read out of `data`,
so acting on it privileges nothing — and it cannot be written down without
becoming one of those keys. So where `--attest` answers a criterion whose
definition names a command, the verb warns, naming the criterion and the
command: the record will show the criterion answered, exactly as a run would
have left it, and will not show that nothing ran. The write proceeds, the exit
code is unchanged, and nothing new goes in the log. The two verbs word it
identically — it is one fact about one flag, and what the verb then does with
the answer is not what the warning is about.

It goes to standard error, with the usage text, and not to the stream the verbs
answer on. Every verb's own output is read by something — a one-line
confirmation as readily as a document — and a diagnostic about how a call was
made is not part of what the call answered. It is not a log line either: the
logger writes JSON by default and is silenced by `--log-level`, and a nudge an
unrelated flag turns off is not one.

**It is a warning and never a refusal.** Attesting a command-settled criterion
is sometimes the only honest answer — the command is broken, the environment it
ran in is gone — and a refusal would be answered by deleting the `command` from
the definition, which hides the obligation itself where the warning hides
nothing.

**Only the flag warns.** A result stated in a file is not warned about, however
it was produced. The one thing detectable about such a result is that it answers
a criterion a command could settle, which is the act this design asks for — a
run recorded when it happened, against the tree it ran on — and a warning that
fires on the honest act is one nobody reads. Telling the two apart inside a file
would mean reading `attest` out of `data`, which is the thing above. That leaves
stating an attestation in a file as a way to go unremarked, and it is accepted:
this is a nudge at an honest moment and not enforcement.

**The board carries none of it.** A row is one line, and the only thing one
could hold is an aggregate over a task's definitions — and the absence of such a
mark would read as "every answer here was demonstrated", the one claim the tool
cannot make, with a command-settled criterion answered by somebody's eye showing
the cleanest row of all. What kind of obligation a criterion is, is a question
about one task's obligations, and `show` is the reading of one task.

## What pitmaster does not do

**It does not run a criterion's command.** A multi-minute build would queue
behind whatever lock the host uses and would run against a tree some other
change may have broken. A close records a run that already happened.

**It does not verify a result.** `exit: 0` sits inside `data`, which the tool
does not read. The acceptance gate checks that every criterion has an answer
and that any tree named resolves; it does not check that the answer is good,
and `exit: 1` is as acceptable to it as `exit: 0`. What checks the answers is
a person reading `show` before closing. The gate is bookkeeping, and the
design says so rather than implying otherwise.

**It is not a security boundary.** A closer supplies its own evidence and
types its own actor. Nothing may be built on two actors differing, because one
credential can spell either. The guarantee is a record of who said what, not
proof that they were entitled to say it.

**It does not read a repository's documentation.** Plan files, indexes and
generated graphs hold no authority. Editing one changes nothing pitmaster
consults.

## Constraints

- Dual use: every operation is available to a person at a terminal, without an
  agent, and the output is legible there.
- One binary, no daemon, no server, no database. The state is a git branch.
- A repository's own tooling may read pitmaster's output; nothing may read its
  state directly.
- No network is required to read state or to decide a gate. The log is a branch
  in the repository, so a board renders and a gate answers offline; only the
  forge verbs reach anything, and only when asked. What `status` says about
  origin is read from the remote-tracking ref for that reason, and says so.

## Considered and rejected

**Choosing a task from `status`.** What the board offered before `next`. It
shows which tasks are ready and not which of them matter, nor which two may not
run together, so every reader supplied the rest.

**Deriving state from merged pull requests.** Measured at 32% of merges
carrying no attribution, and unable to represent work that merged without
being accepted.

**Definitions in the repository's plan files, read at a ref.** The original
design. Rejected: reviewable is not controlled, and the split let a plan edit
orphan a task the log held, create two the log had never registered, and move
the edges that gate what may be started — with no verb called and nothing
refused.

**A `gate` dimension on a dependency** (blocks starting versus blocks
finishing). No user in 446 dependencies.

**A `release` dimension on a dependency** (satisfied on merge versus on
acceptance). 21 users of 446, every one of whose parents has since been
accepted.

**A `force` verb that records the override and does not act on it.** The
original escape hatch, and the thing `--force` replaced. It was built to keep an
exception a line in the log that stands on its own rather than a modifier on
another act, which the flag keeps anyway: the override is still its own event,
appended with the act under one compare-and-swap rather than before it. What the
verb cost was paid every time anybody met a gate. It named one refusal per
invocation, where a gate raises every reason it has at once and three of them
meant three commands; passing `--overrides` twice silently kept the last and
reported success for that one; and it issued the override as a standing grant
with nothing consuming it, so an override written for an act that never happened
sat on the task until the gate stopped raising its refusal. This is recorded
because the verb existed and was removed; a reader of the only authority should
not have to wonder.

**A refusal's name beginning with the verb that raised it** —
`start:blocked:D-1`, `close:blocked:D-1`. It made one fact two names, so one
judgment took two exceptions to record. The asker is wording and belongs in the
sentence, which is where it is.

**One name meaning one waiver, reaching every act that raises it.** The
mechanical reading of the rule above, and it left a hole: a task with no
acceptance criteria at all reached `done` in two commands. What a waiver reaches
is a question about the fact and not about the name ("What a waiver reaches").

**`unadded` as a refusal a `--force` may waive.** It was forceable only because
the start gate raised it, which this document called incoherent and kept anyway —
a description of a defect rather than a justification for one. The waiver wrote
the board a row for a task nobody added, and the mark never cleared. Whether a
refusal may be waived is now its own answer per kind ("The escape hatch").

**One `forced` event carrying a list of the refusals it waived.** It would have
made one event mean several things, where a reader who wants to know what was
waived now counts events of one kind.

**A conflict as two dependencies, or as a dimension on one.** Two edges are a
cycle, which every check refuses, and one edge is an order nobody asked for. A
dimension would put a relation with no direction on the one that is nothing but
direction, and every reader of an edge would have to ask first which it was.

**A state for a task held by a conflict.** It would be a second word for "another
task is in the way", in every total, group and mark on the board, to say what the
line beside the task says already.

**A conflict as a field of the task it was declared on.** The other task would not
hold it, so whoever read that one would see a task with nothing against it, and
the gate would have to search the board for what the task's own definition should
have said. The event names one task because somebody typed one; the board gives
the conflict to both.

**`violated` and `blocked` as one fact.** A dependency declared late would then
waive the acceptance gate's own refusal about that dependency, and an edge
written onto work already under way would gate nothing at all — which is the
opposite of what declaring one is for.

**Reading both spellings of an override's name**, so that a log written before
the name became the fact kept its waivers. It would put two names for one fact
back inside the one comparison that removing them was for, to serve no board that
exists; and the break fails safe, a gate refusing where it used to allow.

**`status` as the name of a result's free-form map.** It already names the
verb that renders the board and the state a task is in.

**`apply -f`, on the Kubernetes model.** `apply` means make reality match this
file, which implies deleting what the file omits. Nothing in an append-only
log is deleted.

**Keeping `exit` interpreted** — refusing a close whose `exit` is non-zero.
It privileges one shape of evidence in a design that has stopped privileging
any, and a command that exits zero having done nothing passes it anyway.

**Reporting that a criterion's command ran.** Not knowable, for the same reason:
what a run would say is inside `data`, so the report would have to key on
`exit`, `tail` or `attest` — privileging the keys this design un-privileged on
purpose — and would still answer wrongly, a file written by hand carrying
`attest` as readily as a runner does and a wrapper that ran nothing writing
`exit: 0`. What is reported instead is the obligation's own kind, which the
definition settles and nothing else can move.

**Refusing an `--attest` that answers a command-settled criterion.** The honest
cases are real, and the refusal's answer is to delete the `command` from the
criterion — which costs every later reader the word `obligation` carries, to
hide one act the warning reports and the log keeps either way.

**Warning on `-f` as well.** It would fire on the act this design asks for,
because a file's provenance is not readable: telling an attestation in one from
a run's output means reading a key out of `data`, and a result recorded from a
file against the tree it ran on is the shape a runner writes.

**A mark on the board's rows saying how a task's criteria are settled.** A row
is one line, which leaves room for an aggregate over the definitions and nothing
else, and the absence of the mark would be read as a claim about the answers.
That is the error the freshness report exists to prevent, in the direction that
reads best exactly where it is worst: a command-settled criterion answered by
somebody's eye would carry the cleanest row on the board.

**A reviewed file of exceptions** for merges that are not task work. It was
paperwork for a design error: the tool was demanding a trailer of every merge,
and the fix was to stop demanding one.

**An importer.** A `migrate` verb read one repository's prior filing system —
a hand-kept `done|busy` file, markdown ledgers in one harness's prose style,
and a shipments table that existed only because that repository's pull request
bodies carried no trailers. It refused a log already holding events, so it had
one run, and no second repository has had those inputs. The reusable part is
`add -f`: a prior record becomes a file, and the file is read by the verb that
reads every other file. This is recorded because the verb existed and was
removed; a reader of the only authority should not have to wonder.

**An enforcement date separate from the adoption boundary.** Same error, one
layer up: it dated a demand that should not have existed.

**`--output mermaid|dot` for the graph.** It would make a shared flag's legal
values depend on which verb read it, and a shared environment key choose a
graph language.

**A fetch in `status`, so the freshness report could name the lag against the
tip origin holds now.** It would put the network inside the verb a person runs
most, which is run constantly, often with no remote in reach and no credentials
to hand, and it would break the constraint that no network is required to read
state. The tracking ref costs nothing and is true about a different thing, which
the report says on the line.

**Deleting a task from the log.** Every commit on the branch appends one event and
names it, and every id hashes the tip it was appended at, so taking an event out
rewrites every one after it, in every copy. It would also lose the one thing worth
keeping about a task nobody did, which is why.

**Printing the freshness only when the copy has drifted.** The absence of a line
would have to be read as "in step", which is the assumption the report exists to
remove, and a line nobody has seen is a line nobody can read the day it appears.

**A last-run age for `sync`.** There is nothing to read it from. An event
carries no timestamp, and a `sync` that found nothing new wrote nothing at all,
so the log holds neither when sync ran nor how long ago. Adding a timestamp to
an event to get it would undo "ordered by position, never by time". The position
of the last shipment is what is true, and it is what the report says.

**A node coloured by its task's state.** A colour is a second vocabulary for
state, kept in step with the statuses by hand, in two grammars, with nothing a
compiler checks — and it is the one part of the document that would have to be
written differently per language, which is how two renderings come to disagree.
A word reads the same in every viewer and every theme.

## Exit codes

They are contract, and the distinction a consumer most needs is between a tool
that refused and a tool that could not look.

| Code | Meaning |
| --- | --- |
| 0 | It did the thing. |
| 1 | It refused: a gate, a retraction, removal or restore of a task it does not apply to, a reconciliation that found two records disagreeing, a check that failed a pull request, an `init` where the clone already sees a board. |
| 2 | The call was malformed. |
| 3 | pitmaster could not carry it out — no log, no repository, a ref it cannot read. |

A caller that treats 1 and 3 alike will retry a refusal and give up on an
outage, both wrong.
