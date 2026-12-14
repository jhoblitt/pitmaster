package task

// The pull-request check is the one gate in this design that sits where
// nobody can choose not to take it, and this file is its judgment.
//
// It checks a trailer that is PRESENT and never demands one. A pull request
// naming no task passes, because a pull request naming no task is simply a
// pull request: several independent things go on in one repository, and a
// one-character typo fix is not a defect for having been nobody's scheduled
// task (owner, 2026-12-14 -- see reconcile.go's head for the ruling). What
// this reads is what an author chose to write: a trailer that does not parse,
// a trailer naming a task on no board, a trailer naming a task nobody claimed.
// Every one of those is answerable in one line of the body by the author who
// is looking at it, which is why every one of them is an error here while a
// reconciliation grades its findings.
//
// What it catches is FORGETTING. It does not catch evasion, and saying so is
// part of the design rather than an admission: a required context is a
// string, and the workflow that answers for that string can be edited by the
// branch it judges -- the first consumer's pull request #734 satisfied its own
// required context with its own copy of the workflow. Every rule below is
// written against the honest mistake: a mistyped id, a task nobody claimed, a
// dependency line somebody added that nothing can read. An author who means to
// get round them has a one-line edit available, and no check this package
// could write closes that.
//
// Two things this check deliberately does not do, and they are what keep it
// usable:
//
//   - It never runs the repository-wide reconciliation. Reconcile reports
//     what the records and the forge disagree about anywhere, and as a
//     required check that makes every merge wait on every unrelated finding.
//     It runs where a branch cannot have edited what judges it instead.
//   - It never writes. The log is the desktop's to write -- Sync is what
//     derives Shipped, from the forge, idempotently -- and this reads a copy
//     fetched from the pushed branch. Two writers with no sync was the lead
//     review finding of the round that produced this design: the claim would
//     live on the desktop where the check cannot see it, and the shipment in
//     CI where no gate reads it.

import (
	"fmt"
	"slices"
	"strings"
)

// The kinds of finding the pull-request check produces. They sit beside the
// load's kinds (def.go, FindingKind) and the reconciliation's (reconcile.go),
// which this check does not produce; ExitCode reads any of the lists.
//
// All but two are errors, which is unlike the reconciliation's graded
// severities and is deliberate. A reconciliation reports on a whole
// repository, where a check that is red for the ordinary state of the board
// is one people learn to ignore. This one reports on a single pull request,
// and it has nothing to say that the author cannot answer in one line of its
// body.
const (
	// FindingTrailer reports a trailer that does not read: a bare `none`
	// carrying no category, a `Task:` line naming nothing, a body that both
	// names a task and says none. The message is ParseTrailer's, which says
	// what to write instead.
	FindingTrailer FindingKind = "trailer"

	// FindingAbsent reports a trailer naming a task on no board: no
	// definition declares it and the log has never registered it. A typo is
	// the ordinary cause, and a trailer nobody can look up records nothing.
	//
	// A reconciliation produces it too, for a MERGED body that named such an
	// id (reconcile.go, reconcileMisnamed). It is the one thing left of the
	// check that used to report every merge naming no task, and the one thing
	// that survived for a reason: a body naming nothing asserts nothing, while
	// a body naming an id nothing declares asserts that a task exists which the
	// board says does not.
	FindingAbsent FindingKind = "absent"

	// FindingUnclaimed reports a trailer naming a task whose claim is not
	// live. This is what actually enforces claiming: withholding the brief
	// never did, because the brief is plan text on the default branch that
	// anybody can read (design, "Claiming is enforced by the check, not by
	// withholding the brief").
	FindingUnclaimed FindingKind = "unclaimed"

	// FindingHeld reports a claimed task whose own prerequisites have not
	// reached the release they name. Without it, "has a Claimed event" would
	// be the whole of the claim test, which claiming a blocked task
	// satisfies -- so starting a blocked task would be free, and the
	// dependency order the plans spent 263 lines declaring would bind
	// nothing.
	FindingHeld FindingKind = "held"

	// FindingUnread reports a claimed task whose dependency declaration
	// pitmaster could not read in full, so this check cannot say whether the
	// task's prerequisites are released: a flagged declaration yields no
	// blockers at all (def.go, FindingKind), and an empty blocker list reads
	// here exactly as a released one would.
	//
	// It is a warning and not an error because 27 of the first consumer's
	// open declarations are flagged on the day this lands, and a check that
	// is red for them teaches its readers to ignore it. It is reported
	// rather than passed over so that what the check is not checking is
	// visible.
	FindingUnread FindingKind = "unread"

	// FindingExempt reports a pull request whose body this check read nothing
	// out of, because a machine composed it.
	//
	// Nothing demands a trailer any more, so this is no longer an exemption
	// from a demand. What it is instead is the statement that a machine-written
	// body asserts nothing its author meant: Dependabot's 32 pull requests in
	// the first consumer's window carry a changelog nobody typed, and a line of
	// one that happens to begin `task:` is not a claim about a task -- it is a
	// release note. Reading one would produce a finding whose author cannot
	// answer it in any number of lines.
	//
	// It is a note rather than silence, so that a reader can see that a body
	// went unread and whose.
	FindingExempt FindingKind = "exempt"
)

// dependencyBots are the authors whose bodies are composed by a machine and so
// read for no trailer at all.
//
// It is a list of two logins and not a pattern over `[bot]`, because reading
// nothing out of a body is a hole in every rule this file has, and widening it
// to every bot would make any app installed on the repository able to assert
// anything unread. A third bot is a deliberate addition here, in a reviewed
// commit.
//
// They are spelled <name>[bot], which is what both normalizers produce:
// appLogin for gh's app/<name>, and botLogin for the bare slug GraphQL returns
// once the forge has typed that actor a Bot.
var dependencyBots = []string{"dependabot[bot]", "dependabot-preview[bot]"}

// dependencyCategory is the kind of work a dependency bot's pull request is
// reported as, and is the word a human would have written.
const dependencyCategory = "dependency"

// AuthorType is what a forge says an author IS, as against what it is called.
//
// The values are GitHub's own: this is the __typename of the Actor interface
// that a pull request's author is, and Bot is the implementor an installed
// App's actor has.
//
// A type is the fact a login is not. More than one GitHub account is called
// `dependabot`: the App's actor, which GraphQL types Bot, and an Organization
// of that name (REST users/dependabot answers type Organization, id 27347476,
// fetched 2026-12-14). A rule reading the name alone cannot tell those apart,
// and a name nobody has registered goes to whoever registers it next -- so
// where the forge states a type, it is what the exemption is decided from.
//
// The empty value is the absence of an answer and not a type of its own: a
// caller holding only a login passes it, and DependencyBotActor falls back to
// the login rule for it.
type AuthorType string

// AuthorBot is the type GitHub gives the actor it attributes an App's work to,
// and the one type a dependency bot can have.
//
// It is the only implementor spelled here. The rest -- User, Organization,
// Mannequin, EnterpriseUserAccount, which with Bot are the whole of Actor's
// possibleTypes, introspected 2026-12-14 -- are refused as a class and not by
// name (DependencyBotActor), so naming them would be a copy of GitHub's schema
// to keep current for no decision it changes.
const AuthorBot AuthorType = "Bot"

// botSuffix is how every GitHub API except GraphQL's Bot.login spells an App
// actor's login.
const botSuffix = "[bot]"

// DependencyBotActor reports whether an author's body was composed by a
// machine, from the type a forge stated and the login it printed.
//
// It exists because one App has three logins. GraphQL's Bot.login is the bare
// slug -- `dependabot` -- while REST's user.login and a workflow event's are
// `dependabot[bot]`, and some of gh's output spells the same App
// `app/dependabot`. A rule reading the login alone must therefore either
// refuse the bare slug, which exempts no bot at all through a GraphQL lookup,
// or accept it, which hands the exemption to the Organization of that name and
// to whoever registers the next one. The type settles it without having to
// choose: an App's actor is the only author GitHub types Bot, and an App's slug
// is unique, so the two this list names are registerable by nobody else.
//
// The three answers:
//
//   - AuthorBot. The author is an App's actor, so all three spellings of its
//     login name the same account and are read as one. The list still decides
//     WHICH bot -- a Bot typed `renovate` is not one -- because leaving a body
//     unread is dependabot's and not every app installed on a repository.
//   - Any other stated type. No exemption, whatever the login says. The forge
//     has answered what this author is and it is not an App, and a login has
//     nothing to add to that.
//   - No type at all. The login rule, DependencyBot, which is what a caller
//     holding only a login gets and accepts only the two spellings a person's
//     account cannot hold.
//
// Falling back wrongly costs one unread body read, which is a finding somebody
// can look at, and never a body left unread that a person wrote.
func DependencyBotActor(kind AuthorType, login string) bool {
	switch kind {
	case AuthorBot:
		return dependencyBot(botLogin(login))
	case "":
		return DependencyBot(login)
	default:
		return false
	}
}

// DependencyBot reports whether an author's body was composed by a machine,
// from a login and nothing else.
//
// It is exported because it is what a caller with no type has: the workflow
// reads the author out of a pull_request event, where a login is the whole of
// what it is given. Where the forge states a type, DependencyBotActor is the
// answer and the type decides; this is its fallback, and the comparison below
// is what makes falling back safe.
//
// The comparison is EXACT against logins that end in [bot], and the only
// thing normalized is gh's other spelling of an App: app/<name> means the App
// whose login is <name>[bot], so it is rewritten to that and then matched like
// any other. The suffix is never stripped, from either side, and never added:
// an account named for a bot is not that bot -- <name> and <name>[bot] are two
// different accounts and only the second can be an App -- so matching a bare
// login would let whoever registered the name have their body go unread.
// Leaving a body unread is a hole in every rule this file has and this matches
// on a string the author of a pull request can influence, so the string it
// matches has to be one only an App can hold.
func DependencyBot(author string) bool {
	return dependencyBot(appLogin(author))
}

// dependencyBot matches one login, already in the [bot] spelling, against the
// list. Its two callers normalize differently and the list is read here only.
func dependencyBot(login string) bool {
	return slices.ContainsFunc(dependencyBots, func(bot string) bool {
		return strings.EqualFold(bot, login)
	})
}

// appLogin rewrites gh's app/<name> spelling of an App into the <name>[bot]
// spelling the forge's own events use. Anything else comes back as it went in,
// suffix and all.
func appLogin(author string) string {
	author = strings.TrimSpace(author)
	const prefix = "app/"
	if len(author) >= len(prefix) && strings.EqualFold(author[:len(prefix)], prefix) {
		return author[len(prefix):] + botSuffix
	}
	return author
}

// botLogin is an App actor's login in the one spelling dependencyBots holds,
// for an author the forge has ALREADY said is an AuthorBot.
//
// That answer is the whole reason it may add the suffix where appLogin may
// not: the bare slug identifies an App here because the type does, and nowhere
// else.
func botLogin(login string) string {
	login = appLogin(login)
	if strings.HasSuffix(strings.ToLower(login), botSuffix) {
		return login
	}
	return login + botSuffix
}

// Proposal is one pull request as the check reads it, and the whole of what
// it reads about one. Every field comes from the forge's event, so the check
// needs no network of its own and nothing in this package shells out to gh.
type Proposal struct {
	// PR identifies the pull request. It is the Loc of every finding below:
	// the thing a reader has to go and look at is the pull request, not a
	// line of a file (def.go, Finding.Loc).
	PR PR

	// Body is the body as it stands now. This check runs before a merge, so
	// now is the only body there is -- which is also why the workflow asks
	// for the edited event: a trailer added after opening has to re-run it.
	Body string

	// Author is the forge login that opened the pull request, read for one
	// reason: a machine-composed body asserts nothing its author meant, so
	// nothing is read out of one (FindingExempt).
	Author string
}

// CheckProposal is every reason this check refuses one pull request. An empty
// list is a pull request it passes.
//
// It tests a trailer that is there and asks for none that is not. A body
// naming no task passes with no finding at all: that is the owner's ruling of
// 2026-12-14, and the reason is in this file's head. So the tests are: a
// trailer that is present parses, every task it names is on the board, each
// one's claim is live, and each one's prerequisites have reached their
// release. A shipment or an acceptance satisfies the claim test as well as a
// live claim does -- see taskFindings, where that rule's reason is -- and
// nothing here compares the claimant with the author: the sanctioned handoff
// has the implementer claim and the controller ship, so caring who shipped
// would make the handoff illegal.
//
// Several tasks are accepted, because work does not come one task to a pull
// request: 4 of the first consumer's merged pull requests carried two tasks
// and 24 of its tasks took two or more. Each named task is tested, and each
// failure is reported, so that an author meeting two of them needs one round
// trip rather than two.
func CheckProposal(p Proposal, g Graph, defs map[string]Def, st map[string]State) []Finding {
	loc := p.PR.String()
	if DependencyBot(p.Author) {
		return []Finding{report(FindingExempt, "", loc, "a machine composed the body of this "+
			dependencyCategory+" pull request, so "+p.Author+
			" asserted nothing in it and nothing was read out of it")}
	}

	named, _, err := ParseTrailer(p.Body)
	switch {
	case err != nil:
		return []Finding{report(FindingTrailer, "", loc, err.Error())}
	case len(named) == 0:
		// A body that names no task, and a body that says `none` with the
		// category of the work it did instead. Neither names a task, and
		// nothing below applies to either: the first asserts nothing, and the
		// second asserts that it is not task work, which is not a claim about
		// a task that this could check.
		return nil
	}

	findings := make([]Finding, 0, len(named))
	for _, id := range named {
		findings = append(findings, taskFindings(g, defs, st, id, loc)...)
	}
	return findings
}

// taskFindings is the check's judgment of one task a trailer named.
func taskFindings(g Graph, defs map[string]Def, st map[string]State, id, loc string) []Finding {
	_, declared := defs[id]
	if st[id].Status == statusUnregistered {
		// Declared and never registered is a different sentence to say than
		// declared nowhere: one is a task somebody has to put on the board,
		// the other is almost always a typo in the trailer.
		if !declared {
			return []Finding{report(FindingAbsent, id, loc, "no task "+id+
				" is on this board: no definition pitmaster read declares it and the log has never registered it, so naming it records nothing")}
		}
		return []Finding{report(FindingUnclaimed, id, loc, "the plans declare "+id+
			" and the log has never registered it, so nobody has claimed it")}
	}

	// The refined status and not the folded one: the fold leaves a
	// registered task at Draft whatever its blockers and its criteria say,
	// and a message calling a blocked task a draft sends its reader to the
	// wrong file (graph.go, Refine).
	switch status := g.Refine(id, st); status {
	case StatusShipped, StatusDone:
		// A shipment or an acceptance satisfies the claim test, and not as a
		// convenience: 179 of the first consumer's tasks are accepted from
		// hand records in the migration, with no Claimed event anywhere,
		// so a follow-up pull request honestly naming one would fail this
		// check while `Task: none` passed it. A check that punishes the
		// honest answer is a check that teaches the other one.
		//
		// Their prerequisites are not re-tested either. The blocker test is
		// about a task being STARTED behind a prerequisite that has not
		// reached its release, and a task that has merged or been accepted
		// is not being started; some of those 179 have prerequisites that
		// are still open, so re-asking would fail exactly the follow-up this
		// rule exists to pass.
		return nil
	case StatusInProgress:
		return heldFindings(g, st, id, loc)
	default:
		return []Finding{report(FindingUnclaimed, id, loc, fmt.Sprintf(
			"%s is %s and no claim on it is live, so this pull request is work nobody recorded starting", id, statusName(status)))}
	}
}

// heldFindings is the other half of the claim test: a live claim on a task
// whose prerequisites have not reached their release is a blocked task
// somebody started, which is the thing "has a Claimed event" cannot tell
// apart from an orderly one.
func heldFindings(g Graph, st map[string]State, id, loc string) []Finding {
	if g.Incomplete(id) {
		return []Finding{report(FindingUnread, id, loc, "pitmaster did not read the whole of what "+id+
			" declares, so this check cannot say its prerequisites are released; settle the declaration and it will")}
	}
	held := g.Unresolved(id, OpClaim, st)
	if len(held) == 0 {
		return nil
	}
	reached := "has"
	if len(held) > 1 {
		reached = "have"
	}
	return []Finding{report(FindingHeld, id, loc, fmt.Sprintf(
		"%s is claimed and waits on %s, which %s not reached the release its declaration names",
		id, strings.Join(held, ", "), reached))}
}

// Load is one ref's definitions and everything the load and the graph build
// could not decide about them. Two of these -- one at the merge base, one at
// the head -- are what the dependency-line lint compares.
type Load struct {
	// Defs are the definitions the ref's plans declare.
	Defs map[string]Def

	// Findings are the load's findings AND the graph's, which means
	// BuildGraph's return and not LoadDefs'. A cycle is among the graph's,
	// and a cycle closed by a line somebody added is one of the three things
	// the lint exists to catch.
	Findings []Finding
}

// CheckPlans is every dependency-line finding a pull request introduces.
//
// It is a comparison and not a reading, because the lines a pull request did
// not write are not its author's to settle: the first consumer's default
// branch holds a cycle and 27 flagged declarations today, and a lint that
// reported them would fail every pull request from the day it landed. What
// this reports is the difference -- a declaration the head cannot parse, a
// prerequisite naming an id nothing declares, a cycle the head closes --
// which is the whole of what the one-time cleanup has to stay cleaned
// against. Measured on the first consumer: 37 of the 78 dependency lines
// added since 2026-11-16 are prose, so a cleanup with no lint decays at about
// the rate it was cleaned.
//
// The findings come back at error severity whatever their kind carries. The
// same kind is a warning when a reconciliation reports it over a whole
// repository, where it is a worklist, and an error here, where it is one line
// in one pull request and the author is looking at it.
//
// A head that declares no task at all while its base declared some is the one
// finding this reports without comparing: a lint over no definitions produces
// no findings, and reading that as a pass is the vacuity this project's
// checks have failed at twice (reconcile.go, FindingVacuous).
func CheckPlans(base, head Load) []Finding {
	if len(base.Defs) > 0 && len(head.Defs) == 0 {
		return []Finding{report(FindingVacuous, "", "", fmt.Sprintf(
			"the base of this pull request declares %d tasks and its head declares none, so this lint read no declaration at all; finding nothing to check is not finding nothing wrong",
			len(base.Defs)))}
	}
	held := make(map[string]int, len(base.Findings))
	for _, f := range base.Findings {
		held[findingKey(f)]++
	}
	var introduced []Finding
	for _, f := range head.Findings {
		key := findingKey(f)
		if held[key] > 0 {
			held[key]--
			continue
		}
		f.Severity = SeverityError
		introduced = append(introduced, f)
	}
	return introduced
}

// findingKey is what makes two findings the same finding for the comparison
// above: the kind, the task and the message, and not the location. A
// declaration that moved because a paragraph above it grew is not a new
// finding, and keying on the line number would report every line below an
// inserted sentence as one. The message carries the declaration's own text
// wherever a dialect could not read it, so an edited line is a different
// message and is reported.
func findingKey(f Finding) string {
	return string(f.Kind) + "\x00" + f.Task + "\x00" + f.Msg
}
