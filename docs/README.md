# pitmaster's documents

`design.md` is the single canonical description of the tool: what a task is,
how its state is kept, what each gate asks, and what was considered and
rejected along the way. It is the authority — where anything else disagrees
with it, it is wrong.

The usage guide is the repository's `README.md`, at the root. Start there to
use pitmaster; start here to understand why it is built the way it is.

`plan.md` is the implementation plan the tool was first built from. It is a
historical record of what was planned, kept because the reasoning in it is
sometimes still the clearest account of a decision, and it is **not**
authoritative: where it describes a verb or a file the design no longer has,
the design governs.

There is no configuration document, and nothing a repository has to carry. A
file used to tell pitmaster where a repository's plan files were and how to
read the dependency declarations in them. pitmaster now owns a task entirely,
so there is nothing left for a repository to state about its own conventions.
The log branch's name is a flag, `--branch`, or `PITMASTER_BRANCH`.

`--config` does name a file, and it holds nothing but flag values: a flag is
read from the command line first, then from `PITMASTER_<FLAG>` in the
environment, then from that file. It says nothing pitmaster could not be told
on the command line, which is why there is no document about it.

`--force` is the one flag read from the command line and from nowhere else. An
override is a decision made per act, and a variable or a file that waived every
gate in front of every later command — with nothing on any command line saying
so — is the escape hatch becoming the route.
