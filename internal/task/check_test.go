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

// chkBody wraps a trailer in the prose a real body carries around it, so that
// no spec passes because the trailer was the only line in the body.
func chkBody(trailer string) string {
	return "What this pull request does, in a sentence.\n\n" + trailer + "\n"
}

// chkBoard is the fixture's board: V23 waits on V22 and S13 on both, so a spec
// can name a task whose prerequisite is open without inventing a dependency.
// The events given are appended after the three tasks exist.
func chkBoard(events ...task.Event) task.Board {
	return task.Fold(append([]task.Event{
		withCriteria("V22", "c"),
		withCriteria("V23", "c"),
		withCriteria("S13", "c"),
		task.DependEvent("V23", []string{"V22"}, "specs", ""),
		task.DependEvent("S13", []string{"V22", "V23"}, "specs", ""),
	}, events...))
}

// chkCheck runs the check over a board.
func chkCheck(body, author string, b task.Board) []task.Finding {
	GinkgoHelper()
	return task.CheckProposal(task.Proposal{PR: chkPR(), Body: body, Author: author}, b)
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

// accepted is the acts that take a task from startable to accepted.
func accepted(id string) []task.Event {
	return []task.Event{act(id, task.Started), act(id, task.Closed)}
}

// chkStarted is the board a passing pull request is checked against: V22
// accepted, so V23's dependency is satisfied, and V23 started.
func chkStarted() task.Board {
	return chkBoard(append(accepted("V22"), act("V23", task.Started))...)
}

var _ = Describe("the pull-request check", func() {
	It("passes a pull request naming a started task whose dependencies are done", func() {
		Expect(chkCheck(chkBody("Task: V23"), "jhoblitt", chkStarted())).To(BeEmpty())
	})

	// The owner's ruling of 2026-12-14. A pull request naming no task is
	// simply a pull request: several independent things go on in one
	// repository, and a one-character typo fix is not a defect for having been
	// nobody's scheduled task. This check reads a trailer that is there and
	// demands none that is not.
	It("passes a pull request whose body names no task at all", func() {
		findings := chkCheck("What this pull request does, and no trailer.", "jhoblitt", chkStarted())
		Expect(findings).To(BeEmpty())
		Expect(task.ExitCode(findings)).To(Equal(0))
	})

	It("passes an empty body, which is the body a pull request opened by a script has", func() {
		Expect(chkCheck("", "jhoblitt", chkStarted())).To(BeEmpty())
	})

	It("fails a bare none, which asserts that the merge was not task work and nothing about what it was", func() {
		found := chkOne(chkCheck(chkBody("Task: none"), "jhoblitt", chkStarted()))
		Expect(found.Kind).To(Equal(task.FindingTrailer))
		Expect(found.Msg).To(ContainSubstring("category"))
	})

	It("passes none with a category, which is a recorded answer and not an omission", func() {
		Expect(chkCheck(chkBody("Task: none (registry)"), "jhoblitt", chkStarted())).To(BeEmpty())
	})

	It("passes none with a stated reason under other, since a forced-fit category is worse", func() {
		Expect(chkCheck(chkBody("Task: none (other: the release workflow needed a tag)"),
			"jhoblitt", chkStarted())).To(BeEmpty())
	})

	It("fails a body that both names a task and says none", func() {
		Expect(chkKinds(chkCheck(chkBody("Task: V23\nTask: none (plan)"), "jhoblitt", chkStarted()))).
			To(Equal([]task.FindingKind{task.FindingTrailer}))
	})

	It("fails a trailer naming a task no board holds", func() {
		found := chkOne(chkCheck(chkBody("Task: ZZ-99"), "jhoblitt", chkStarted()))
		Expect(found.Kind).To(Equal(task.FindingAbsent))
		Expect(found.Task).To(Equal("ZZ-99"))
		Expect(found.Level()).To(Equal(task.SeverityError))
	})

	It("fails a trailer naming a removed task as one on no board, and says it was removed", func() {
		found := chkOne(chkCheck(chkBody("Task: V22"), "jhoblitt", chkBoard(removed("V22", "r"))))
		Expect(found.Kind).To(Equal(task.FindingAbsent))
		Expect(found.Task).To(Equal("V22"))
		Expect(found.Level()).To(Equal(task.SeverityError))
		Expect(found.Msg).To(ContainSubstring("V22 was removed"))
		Expect(found.Msg).To(ContainSubstring("restore"))
	})

	It("fails a task nobody has started, naming the status the board reports", func() {
		found := chkOne(chkCheck(chkBody("Task: V22"), "jhoblitt", chkBoard()))
		Expect(found.Kind).To(Equal(task.FindingUnclaimed))
		Expect(found.Msg).To(ContainSubstring(string(task.StatusReady)))
	})

	It("names a blocked task blocked rather than draft, which is where the fold leaves it", func() {
		found := chkOne(chkCheck(chkBody("Task: V23"), "jhoblitt", chkBoard()))
		Expect(found.Msg).To(ContainSubstring(string(task.StatusBlocked)))
	})

	It("fails a started task whose dependency is not done", func() {
		found := chkOne(chkCheck(chkBody("Task: V23"), "jhoblitt", chkBoard(act("V23", task.Started))))
		Expect(found.Kind).To(Equal(task.FindingHeld))
		Expect(found.Msg).To(ContainSubstring("waits on V22, which is not done"))
	})

	It("names every unsatisfied dependency in one finding, because the decision is about the pull request", func() {
		found := chkOne(chkCheck(chkBody("Task: S13"), "jhoblitt", chkBoard(act("S13", task.Started))))
		Expect(found.Msg).To(ContainSubstring("waits on V22, V23, which are not done"))
	})

	It("passes a shipped task, so a follow-up naming work that merged is not punished for honesty", func() {
		Expect(chkCheck(chkBody("Task: V23"), "jhoblitt",
			chkBoard(append(accepted("V22"), act("V23", task.Shipped))...))).To(BeEmpty())
	})

	It("passes an accepted task", func() {
		Expect(chkCheck(chkBody("Task: V23"), "jhoblitt",
			chkBoard(append(accepted("V22"), accepted("V23")...)...))).To(BeEmpty())
	})

	It("does not re-ask the dependencies of a shipped or accepted task, which is not being started", func() {
		Expect(chkCheck(chkBody("Task: V23"), "jhoblitt", chkBoard(act("V23", task.Shipped)))).To(BeEmpty())
		Expect(chkCheck(chkBody("Task: V23"), "jhoblitt", chkBoard(accepted("V23")...))).To(BeEmpty())
	})

	It("checks every task a trailer names, on several lines or one", func() {
		Expect(chkKinds(chkCheck(chkBody("Task: V23\nTask: S13"), "jhoblitt", chkStarted()))).
			To(Equal([]task.FindingKind{task.FindingUnclaimed}))
		Expect(chkKinds(chkCheck(chkBody("Task: V23, S13"), "jhoblitt", chkStarted()))).
			To(Equal([]task.FindingKind{task.FindingUnclaimed}))
	})

	It("reports a task named twice once", func() {
		Expect(chkKinds(chkCheck(chkBody("Task: ZZ-99\nTask: ZZ-99"), "jhoblitt", chkStarted()))).
			To(Equal([]task.FindingKind{task.FindingAbsent}))
	})

	It("reads a dependency bot as none: dependency, because its body is the forge's and carries no trailer", func() {
		findings := chkCheck("Bumps golang.org/x/net from 0.63.0 to 0.64.0.", "dependabot[bot]", chkStarted())
		found := chkOne(findings)
		Expect(found.Kind).To(Equal(task.FindingExempt))
		Expect(found.Level()).To(Equal(task.SeverityNote))
		Expect(found.Loc).To(Equal(chkLoc))
		Expect(task.ExitCode(findings)).To(Equal(0))
	})

	It("compares the bot's login without regard to case, as the forge does", func() {
		Expect(chkKinds(chkCheck("", "Dependabot[Bot]", chkStarted()))).
			To(Equal([]task.FindingKind{task.FindingExempt}))
	})

	It("reads every other bot's body: the hole is dependabot's two logins and not every app", func() {
		// An empty body passes for everybody now, so the spec needs a body
		// whose reading is visible: this one names a task on no board, which
		// is reported for an author whose body is read and reported for
		// nobody whose body is not.
		Expect(chkKinds(chkCheck(chkBody("Task: V99"), "renovate[bot]", chkStarted()))).
			To(Equal([]task.FindingKind{task.FindingAbsent}))
		Expect(chkKinds(chkCheck(chkBody("Task: V99"), "dependabot[bot]", chkStarted()))).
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
		Expect(chkKinds(chkCheck(chkBody("Task: V99"), "dependabot", chkStarted()))).
			To(Equal([]task.FindingKind{task.FindingAbsent}))
	})
})
