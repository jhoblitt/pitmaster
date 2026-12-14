package task_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// The pull request every spec here is about, and the location a finding
// names it by. A pull request is owner/repo#number everywhere in this
// package, because work lands in three repositories and the numbers collide.
func chkPR() task.PR {
	return task.PR{Owner: "jhoblitt", Repo: "rgw-go", Number: 741}
}

const chkLoc = "jhoblitt/rgw-go#741"

// chkBlockers is the fixture's dependency order: V23 waits on V22's
// acceptance and S13 on both, so a spec can claim a task whose prerequisite
// is open without inventing a declaration.
func chkBlockers() map[string][]task.Blocker {
	return map[string][]task.Blocker{
		"V22": nil,
		"V23": {claim("V22", task.ReleaseDone)},
		"S13": {claim("V22", task.ReleaseDone), claim("V23", task.ReleaseDone)},
	}
}

// chkBody wraps a trailer in the prose a real body carries around it, so that
// no spec passes because the trailer was the only line in the body.
func chkBody(trailer string) string {
	return "What this pull request does, in a sentence.\n\n" + trailer + "\n"
}

// checkProposal runs the check over the fixture: the statuses are the log's
// half of the board and the findings are a load's, which is what holds a task
// whose declaration pitmaster could not read in full.
func checkProposal(body, author string, statuses map[string]task.Status, findings ...task.Finding) []task.Finding {
	GinkgoHelper()
	defs := defsWith(chkBlockers())
	g, _ := graphOf(defs, findings...)
	return task.CheckProposal(
		task.Proposal{PR: chkPR(), Body: body, Author: author},
		g, defs, board(statuses))
}

// chkKinds is the kind of every finding, in the order they were reported.
func chkKinds(findings []task.Finding) []task.FindingKind {
	kinds := make([]task.FindingKind, 0, len(findings))
	for _, f := range findings {
		kinds = append(kinds, f.Kind)
	}
	return kinds
}

// chkOne is the one finding a spec expects, failing the spec rather than
// panicking where there are none or several.
func chkOne(findings []task.Finding) task.Finding {
	GinkgoHelper()
	Expect(findings).To(HaveLen(1), "%v", chkKinds(findings))
	return findings[0]
}

// chkClaimed is the board a passing pull request is checked against: V22
// accepted, so V23's prerequisite is released, and V23 claimed.
func chkClaimed() map[string]task.Status {
	return map[string]task.Status{"V22": task.StatusDone, "V23": task.StatusInProgress}
}

var _ = Describe("the pull-request check", func() {
	It("passes a pull request naming a claimed task whose prerequisites are released", func() {
		Expect(checkProposal(chkBody("Task: V23"), "jhoblitt", chkClaimed())).To(BeEmpty())
	})

	// The owner's ruling of 2026-12-14. A pull request naming no task is
	// simply a pull request: several independent things go on in one
	// repository, and a one-character typo fix is not a defect for having been
	// nobody's scheduled task. This check reads a trailer that is there and
	// demands none that is not.
	It("passes a pull request whose body names no task at all", func() {
		findings := checkProposal("What this pull request does, and no trailer.", "jhoblitt", chkClaimed())
		Expect(findings).To(BeEmpty())
		Expect(task.ExitCode(findings)).To(Equal(0))
	})

	It("passes an empty body, which is the body a pull request opened by a script has", func() {
		Expect(checkProposal("", "jhoblitt", chkClaimed())).To(BeEmpty())
	})

	It("fails a bare none, which asserts that the merge was not task work and nothing about what it was", func() {
		found := chkOne(checkProposal(chkBody("Task: none"), "jhoblitt", chkClaimed()))
		Expect(found.Kind).To(Equal(task.FindingTrailer))
		Expect(found.Msg).To(ContainSubstring("category"))
	})

	It("passes none with a category, which is a recorded answer and not an omission", func() {
		Expect(checkProposal(chkBody("Task: none (registry)"), "jhoblitt", chkClaimed())).To(BeEmpty())
	})

	It("passes none with a stated reason under other, since a forced-fit category is worse", func() {
		Expect(checkProposal(chkBody("Task: none (other: the release workflow needed a tag)"),
			"jhoblitt", chkClaimed())).To(BeEmpty())
	})

	It("fails a body that both names a task and says none", func() {
		Expect(chkKinds(checkProposal(chkBody("Task: V23\nTask: none (plan)"), "jhoblitt", chkClaimed()))).
			To(Equal([]task.FindingKind{task.FindingTrailer}))
	})

	It("fails a trailer naming a task no definition declares and no log registered", func() {
		found := chkOne(checkProposal(chkBody("Task: ZZ-99"), "jhoblitt", chkClaimed()))
		Expect(found.Kind).To(Equal(task.FindingAbsent))
		Expect(found.Task).To(Equal("ZZ-99"))
		Expect(found.Level()).To(Equal(task.SeverityError))
	})

	It("fails a declared task the log has never registered, and says so in those words", func() {
		found := chkOne(checkProposal(chkBody("Task: V22"), "jhoblitt", map[string]task.Status{}))
		Expect(found.Kind).To(Equal(task.FindingUnclaimed))
		Expect(found.Msg).To(ContainSubstring("never registered"))
	})

	It("fails a task nobody has claimed, naming the status the graph refines it to", func() {
		found := chkOne(checkProposal(chkBody("Task: V22"), "jhoblitt",
			map[string]task.Status{"V22": task.StatusDraft}))
		Expect(found.Kind).To(Equal(task.FindingUnclaimed))
		Expect(found.Msg).To(ContainSubstring(string(task.StatusReady)))
	})

	It("names a blocked task blocked rather than draft, which is where the fold leaves it", func() {
		found := chkOne(checkProposal(chkBody("Task: V23"), "jhoblitt",
			map[string]task.Status{"V22": task.StatusDraft, "V23": task.StatusDraft}))
		Expect(found.Msg).To(ContainSubstring(string(task.StatusBlocked)))
	})

	It("fails a claimed task whose prerequisite has not reached its release", func() {
		found := chkOne(checkProposal(chkBody("Task: V23"), "jhoblitt",
			map[string]task.Status{"V22": task.StatusDraft, "V23": task.StatusInProgress}))
		Expect(found.Kind).To(Equal(task.FindingHeld))
		Expect(found.Msg).To(ContainSubstring("waits on V22, which has not reached"))
	})

	It("names every unreleased prerequisite in one finding, because the decision is about the pull request", func() {
		found := chkOne(checkProposal(chkBody("Task: S13"), "jhoblitt",
			map[string]task.Status{"V22": task.StatusDraft, "V23": task.StatusDraft, "S13": task.StatusInProgress}))
		Expect(found.Msg).To(ContainSubstring("waits on V22, V23, which have not reached"))
	})

	It("passes a shipped task, so a follow-up naming a backfilled task is not punished for honesty", func() {
		Expect(checkProposal(chkBody("Task: V23"), "jhoblitt",
			map[string]task.Status{"V22": task.StatusDone, "V23": task.StatusShipped})).To(BeEmpty())
	})

	It("passes an accepted task", func() {
		Expect(checkProposal(chkBody("Task: V23"), "jhoblitt",
			map[string]task.Status{"V22": task.StatusDone, "V23": task.StatusDone})).To(BeEmpty())
	})

	It("does not re-ask the prerequisites of a shipped or accepted task, which is not being started", func() {
		Expect(checkProposal(chkBody("Task: V23"), "jhoblitt",
			map[string]task.Status{"V22": task.StatusDraft, "V23": task.StatusShipped})).To(BeEmpty())
		Expect(checkProposal(chkBody("Task: V23"), "jhoblitt",
			map[string]task.Status{"V22": task.StatusDraft, "V23": task.StatusDone})).To(BeEmpty())
	})

	It("reports a claimed task whose declaration was not read in full, and does not fail for it", func() {
		findings := checkProposal(chkBody("Task: V23"), "jhoblitt",
			map[string]task.Status{"V23": task.StatusInProgress},
			task.Finding{Kind: task.FindingFlagged, Task: "V23", Msg: "the rationale names an id the list does not"})
		found := chkOne(findings)
		Expect(found.Kind).To(Equal(task.FindingUnread))
		Expect(found.Level()).To(Equal(task.SeverityWarn))
		Expect(task.ExitCode(findings)).To(Equal(0))
	})

	It("checks every task a trailer names, on several lines or one", func() {
		statuses := map[string]task.Status{"V22": task.StatusDone, "V23": task.StatusInProgress}
		Expect(chkKinds(checkProposal(chkBody("Task: V23\nTask: S13"), "jhoblitt", statuses))).
			To(Equal([]task.FindingKind{task.FindingUnclaimed}))
		Expect(chkKinds(checkProposal(chkBody("Task: V23, S13"), "jhoblitt", statuses))).
			To(Equal([]task.FindingKind{task.FindingUnclaimed}))
	})

	It("reports a task named twice once", func() {
		Expect(chkKinds(checkProposal(chkBody("Task: ZZ-99\nTask: ZZ-99"), "jhoblitt", chkClaimed()))).
			To(Equal([]task.FindingKind{task.FindingAbsent}))
	})

	It("reads a dependency bot as none: dependency, because its body is the forge's and carries no trailer", func() {
		findings := checkProposal("Bumps golang.org/x/net from 0.63.0 to 0.64.0.", "dependabot[bot]", chkClaimed())
		found := chkOne(findings)
		Expect(found.Kind).To(Equal(task.FindingExempt))
		Expect(found.Level()).To(Equal(task.SeverityNote))
		Expect(found.Loc).To(Equal(chkLoc))
		Expect(task.ExitCode(findings)).To(Equal(0))
	})

	It("compares the bot's login without regard to case, as the forge does", func() {
		Expect(chkKinds(checkProposal("", "Dependabot[Bot]", chkClaimed()))).
			To(Equal([]task.FindingKind{task.FindingExempt}))
	})

	It("reads every other bot's body: the hole is dependabot's two logins and not every app", func() {
		// An empty body passes for everybody now, so the spec needs a body
		// whose reading is visible: this one names a task on no board, which
		// is reported for an author whose body is read and reported for
		// nobody whose body is not.
		Expect(chkKinds(checkProposal(chkBody("Task: V99"), "renovate[bot]", chkClaimed()))).
			To(Equal([]task.FindingKind{task.FindingAbsent}))
		Expect(chkKinds(checkProposal(chkBody("Task: V99"), "dependabot[bot]", chkClaimed()))).
			To(Equal([]task.FindingKind{task.FindingExempt}))
	})

	// The exemption matches a string the author of a pull request can
	// influence, so what it matches has to be one only an App can hold.
	// <name> and <name>[bot] are two accounts and only the second can be an
	// App: an earlier version of this compared the names with the suffix
	// stripped from BOTH sides, which handed the exemption to whoever
	// registered the bare name.
	DescribeTable("exempts an App's login and nothing merely shaped like one",
		func(author string, exempt bool) {
			Expect(task.DependencyBot(author)).To(Equal(exempt), "author %q", author)
		},
		Entry("the App's login", "dependabot[bot]", true),
		Entry("the account that preceded it", "dependabot-preview[bot]", true),
		Entry("gh's other spelling of the same App", "app/dependabot", true),
		Entry("that spelling in another case", "App/Dependabot", true),
		Entry("the login with whitespace around it", " dependabot[bot] ", true),
		Entry("a human account named for the bot", "dependabot", false),
		Entry("the same in another case", "Dependabot", false),
		Entry("a human account named for the older bot", "dependabot-preview", false),
		Entry("a login that merely ends in the bot's", "notdependabot[bot]", false),
		Entry("a login that merely begins with it", "dependabot-helper[bot]", false),
		Entry("the suffix on its own", "[bot]", false),
		Entry("nobody at all", "", false),
	)

	// And the answer where the forge states what the account IS, which is
	// what the login rule above cannot do on its own: GraphQL returns an
	// App's actor as the bare slug `dependabot`, so the rule that refuses an
	// account merely NAMED for the bot refuses the bot itself through that
	// lookup. The type is the part a person cannot register.
	DescribeTable("lets the forge's own statement of what an author is decide",
		func(kind task.AuthorType, login string, exempt bool) {
			Expect(task.DependencyBotActor(kind, login)).To(Equal(exempt),
				"author %q typed %q", login, kind)
		},
		Entry("the login GraphQL prints for the App, with its type",
			task.AuthorBot, "dependabot", true),
		Entry("the bot that preceded it, in the same spelling",
			task.AuthorBot, "dependabot-preview", true),
		Entry("the same App as REST and a workflow event spell it",
			task.AuthorBot, "dependabot[bot]", true),
		Entry("the same App as some of gh's output spells it",
			task.AuthorBot, "app/dependabot", true),
		Entry("a Bot the list does not name, since the hole is dependabot's and not every app's",
			task.AuthorBot, "renovate", false),
		Entry("a Bot whose slug merely contains the bot's",
			task.AuthorBot, "notdependabot", false),
		Entry("a Bot with no login at all",
			task.AuthorBot, "", false),
		// An account that is not the App is what the exemption has to refuse,
		// and with the type it is no longer delicate. The Organization is not
		// hypothetical: REST users/dependabot is one, id 27347476, so that
		// login names two accounts and only one of them is the bot.
		Entry("a person who registered the bot's name",
			task.AuthorType("User"), "dependabot", false),
		Entry("the Organization that really does hold that login",
			task.AuthorType("Organization"), "dependabot", false),
		Entry("an account that is not an App, whatever its login looks like",
			task.AuthorType("User"), "dependabot[bot]", false),
		// A type that is not Bot is the forge answering that this author is
		// not an App, and a type nothing here recognizes is no reason to
		// leave a body unread either: refusing it costs a dependency bump's
		// changelog read for a trailer it does not have, which finds none,
		// where admitting it would leave a body unread on a word this code
		// cannot interpret.
		Entry("a type GitHub's schema does not have",
			task.AuthorType("DependabotActor"), "dependabot[bot]", false),
		// No type is the workflow's position: it reads the author out of a
		// pull_request event and has a login and nothing else, so the login
		// rule is the whole answer there.
		Entry("no type, and the login only an App can hold",
			task.AuthorType(""), "dependabot[bot]", true),
		Entry("no type, and gh's other spelling of it",
			task.AuthorType(""), "app/dependabot", true),
		Entry("no type, and the bare name, which nothing may read as the App",
			task.AuthorType(""), "dependabot", false),
	)

	It("reads the body of a human account named for the bot, like anybody else's", func() {
		// The whole of why the above matters: a body nobody reads can assert
		// whatever it likes, and the login comparison is all that stands
		// between this account and that.
		Expect(chkKinds(checkProposal(chkBody("Task: V99"), "dependabot", chkClaimed()))).
			To(Equal([]task.FindingKind{task.FindingAbsent}))
	})
})

// chkLoad is one ref's definitions and the findings its load and graph
// produced.
func chkLoad(defs map[string]task.Def, findings ...task.Finding) task.Load {
	return task.Load{Defs: defs, Findings: findings}
}

// chkFlagged is a finding of the kind a dependency line nobody can read
// produces, at a location.
func chkFlagged(id, loc, msg string) task.Finding {
	return task.Finding{Kind: task.FindingFlagged, Task: id, Loc: loc, Msg: msg}
}

var _ = Describe("the dependency-line lint", func() {
	var defs map[string]task.Def

	BeforeEach(func() {
		defs = defsWith(chkBlockers())
	})

	It("reports nothing where the head holds the findings the base already held", func() {
		held := chkFlagged("V23", "docs/plans/v.md:12", "the rationale names FD-10, which the list before it does not")
		Expect(task.CheckPlans(chkLoad(defs, held), chkLoad(defs, held))).To(BeEmpty())
	})

	It("reports a finding the head introduces, at error severity whatever its kind carries", func() {
		introduced := chkFlagged("S13", "docs/plans/s.md:40", "the declaration \"after the review\" does not read as a list of task ids")
		findings := task.CheckPlans(chkLoad(defs), chkLoad(defs, introduced))
		found := chkOne(findings)
		Expect(found.Kind).To(Equal(task.FindingFlagged))
		Expect(found.Msg).To(Equal(introduced.Msg))
		Expect(found.Level()).To(Equal(task.SeverityError))
		Expect(task.ExitCode(findings)).To(Equal(1))
		Expect(introduced.Level()).To(Equal(task.SeverityWarn),
			"the kind itself stays a warning: a reconciliation reports the same line as a worklist")
	})

	It("does not report a finding whose line only moved", func() {
		base := chkFlagged("V23", "docs/plans/v.md:12", "the rationale names FD-10, which the list before it does not")
		moved := chkFlagged("V23", "docs/plans/v.md:47", "the rationale names FD-10, which the list before it does not")
		Expect(task.CheckPlans(chkLoad(defs, base), chkLoad(defs, moved))).To(BeEmpty())
	})

	It("reports the second of two identical findings where the base held one", func() {
		one := chkFlagged("V23", "docs/plans/v.md:12", "the rationale names FD-10, which the list before it does not")
		Expect(task.CheckPlans(chkLoad(defs, one), chkLoad(defs, one, one))).To(HaveLen(1))
	})

	It("reports a head that declares no task at all, rather than passing a lint that read nothing", func() {
		findings := task.CheckPlans(chkLoad(defs), chkLoad(nil))
		found := chkOne(findings)
		Expect(found.Kind).To(Equal(task.FindingVacuous))
		Expect(found.Level()).To(Equal(task.SeverityError))
	})

	It("reports nothing where neither ref declares a task, which is a repository with no plans yet", func() {
		Expect(task.CheckPlans(chkLoad(nil), chkLoad(nil))).To(BeEmpty())
	})

	It("fails a pull request whose declarations close a cycle", func() {
		baseDefs := defsWith(map[string][]task.Blocker{
			"V22": nil,
			"V23": {claim("V22", task.ReleaseDone)},
		})
		_, baseFindings := graphOf(baseDefs)
		headDefs := defsWith(map[string][]task.Blocker{
			"V22": {claim("V23", task.ReleaseDone)},
			"V23": {claim("V22", task.ReleaseDone)},
		})
		_, headFindings := graphOf(headDefs)

		Expect(baseFindings).To(BeEmpty())
		findings := task.CheckPlans(
			task.Load{Defs: baseDefs, Findings: baseFindings},
			task.Load{Defs: headDefs, Findings: headFindings})
		Expect(chkKinds(findings)).To(Equal([]task.FindingKind{task.FindingCycle}))
		Expect(task.ExitCode(findings)).To(Equal(1))
	})

	It("fails a pull request whose declaration names an id nothing declares", func() {
		// The finding is a load's rather than the graph's: an edge on an id
		// no definition declares is a real edge that holds the task, and it
		// is the dialect reading the line that reports the name (markdown.go,
		// resolve).
		unknown := task.Finding{
			Kind: task.FindingUnknown, Task: "V23", Loc: "docs/plans/v.md:12",
			Msg: "the prerequisite ZZ-99 names a task no definition declares",
		}
		findings := task.CheckPlans(chkLoad(defs), chkLoad(defs, unknown))
		Expect(chkKinds(findings)).To(Equal([]task.FindingKind{task.FindingUnknown}))
		Expect(task.ExitCode(findings)).To(Equal(1))
	})
})
