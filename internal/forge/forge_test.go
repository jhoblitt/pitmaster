package forge_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/forge"
	"github.com/jhoblitt/pitmaster/internal/task"
)

// listed is one pull request as the query returns it, which is the only shape
// this package parses.
type listed struct {
	Number   int    `json:"number"`
	Body     string `json:"body"`
	MergedAt string `json:"mergedAt"`

	// LastEditedAt is raw so that a spec can seed all three of the forge's
	// answers: the field absent, the field null, and the field a time. The
	// first two are what task.Edit exists to keep apart.
	LastEditedAt json.RawMessage `json:"lastEditedAt,omitempty"`

	MergeCommit map[string]any `json:"mergeCommit"`

	// Author is raw so that a spec can seed both halves of what the query
	// asks for, and either half alone: GraphQL types an App's actor Bot and
	// prints its login as the bare slug, so a login with no type beside it is
	// a different answer and task.DependencyBotActor reads it differently.
	Author map[string]any `json:"author"`
}

func merged(number int, mergedAt, body string) listed {
	return listed{
		Number:      number,
		Body:        body,
		MergedAt:    mergedAt,
		MergeCommit: map[string]any{"oid": strings.Repeat("a", 39) + string(rune('0'+number%10))},
		Author:      map[string]any{"__typename": "User", "login": "jhoblitt"},
	}
}

// editedAt is one pull request whose body the forge dates an edit to. When
// decides everything below: before its merge is the ordinary flow, after it is
// what the control is for.
func editedAt(pr listed, when string) listed {
	pr.LastEditedAt = json.RawMessage(strconv.Quote(when))
	return pr
}

// nullEdit is one pull request the forge says has never been edited, which it
// spells as a null. merged leaves the field out altogether, which is the
// different answer: nobody asked.
func nullEdit(pr listed) listed {
	pr.LastEditedAt = json.RawMessage("null")
	return pr
}

// runner answers the lookup's query from a seeded table, a page per call, and
// records every call so a spec can assert how many were made.
type runner struct {
	// byRepo is each repository's pages in order. One page is the ordinary
	// case; two is what the cursor loop is for.
	byRepo map[string][][]listed
	calls  [][]string
	fail   error
}

func (r *runner) run(args ...string) ([]byte, error) {
	r.calls = append(r.calls, args)
	if r.fail != nil {
		return nil, r.fail
	}
	// lastEditedAt is not in gh's pull-request JSON, so the fetch cannot be
	// `gh pr list`. This pins the one reason it is a GraphQL query.
	Expect(args[:2]).To(Equal([]string{"api", "graphql"}))

	repo, cursor := "", ""
	for _, a := range args {
		if query, found := strings.CutPrefix(a, "q="); found {
			Expect(query).To(ContainSubstring("is:merged"))
			for field := range strings.FieldsSeq(query) {
				if name, isRepo := strings.CutPrefix(field, "repo:"); isRepo {
					repo = name
				}
			}
		}
		if after, found := strings.CutPrefix(a, "cursor="); found {
			cursor = after
		}
	}

	pages := r.byRepo[repo]
	index := 0
	if cursor != "" {
		// The cursor this runner hands out ends in the next page's index.
		index = int(cursor[len(cursor)-1] - '0')
	}
	var nodes []listed
	if index < len(pages) {
		nodes = pages[index]
	}
	data, err := json.Marshal(map[string]any{
		"data": map[string]any{
			"search": map[string]any{
				"pageInfo": map[string]any{
					"hasNextPage": index+1 < len(pages),
					"endCursor":   fmt.Sprintf("cursor-%d", index+1),
				},
				"nodes": nodes,
			},
		},
	})
	Expect(err).NotTo(HaveOccurred())
	return data, nil
}

// sentQuery is the GraphQL document the lookup sent gh, which is the only
// place a spec can read it: searchQuery is unexported, and every spec below
// answers from this stub, which would happily return a field the real query
// never asked for.
func sentQuery(calls [][]string) string {
	GinkgoHelper()
	Expect(calls).NotTo(BeEmpty(), "the lookup made no call to gh")
	for _, arg := range calls[0] {
		if query, found := strings.CutPrefix(arg, "query="); found {
			return query
		}
	}
	Fail("the lookup sent gh no query= argument")
	return ""
}

// onePage seeds one repository with a single page of results.
func (r *runner) onePage(repo string, prs ...listed) {
	r.byRepo[repo] = [][]listed{prs}
}

const boundary = "2026-12-01T00:00:00Z"

func at(t string) time.Time {
	parsed, err := time.Parse(time.RFC3339, t)
	Expect(err).NotTo(HaveOccurred())
	return parsed
}

var _ = Describe("the gh-backed lookup", func() {
	var r *runner

	BeforeEach(func() {
		r = &runner{byRepo: map[string][][]listed{}}
	})

	// build is the lookup under test: two repositories, a boundary, and two
	// ids the board declares.
	build := func(repos ...string) (*forge.Lookup, error) {
		if len(repos) == 0 {
			repos = []string{"jhoblitt/rgw-go"}
		}
		return forge.New(forge.Options{
			Repos: repos,
			Since: at(boundary),
			Known: []string{"S1", "S2"},
			Run:   r.run,
		})
	}

	Describe("the one fetch", func() {
		It("asks the forge once per repository, however many tasks are looked up", func() {
			r.onePage("jhoblitt/rgw-go",
				merged(1, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"),
				merged(2, "2026-12-03T10:00:00Z", "another\n\nTask: S2\n"),
			)
			r.onePage("jhoblitt/ceph",
				merged(3, "2026-12-04T10:00:00Z", "a test\n\nTask: S1\n"),
			)
			lookup, err := build("jhoblitt/rgw-go", "jhoblitt/ceph")
			Expect(err).NotTo(HaveOccurred())

			// Sync calls MergedFor once per task the log holds -- 264 of them
			// on the first consumer's day one -- so a lookup that asked the
			// forge per task would make 264 round trips.
			for range 50 {
				_, first := lookup.MergedFor("S1")
				Expect(first).NotTo(HaveOccurred())
				_, second := lookup.MergedFor("S2")
				Expect(second).NotTo(HaveOccurred())
			}
			_, err = lookup.MergedNamingUnknown()
			Expect(err).NotTo(HaveOccurred())

			Expect(r.calls).To(HaveLen(2), "one call per repository and no more")
		})

		It("asks the forge what KIND of account the author is, and not only its name", func() {
			r.onePage("jhoblitt/rgw-go", merged(4, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"))
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())
			_, err = lookup.MergedNamingUnknown()
			Expect(err).NotTo(HaveOccurred())

			// The DOCUMENT, not the answer. GraphQL prints an App's actor
			// login as the bare slug, so a query selecting login alone
			// matched no dependency bot at all through this lookup while the
			// workflow's own path matched them: whether a body was composed by
			// a machine is decided from __typename, and it has to be asked
			// for.
			Expect(sentQuery(r.calls)).To(MatchRegexp(`author\s*\{[^}]*\b__typename\b[^}]*\}`),
				"the author selection must ask for __typename")
		})

		It("reports the failure to every caller rather than reading as an empty forge", func() {
			r.fail = errors.New("gh: not authenticated")
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			_, first := lookup.MergedFor("S1")
			Expect(first).To(MatchError(ContainSubstring("not authenticated")))
			_, second := lookup.MergedNamingUnknown()
			Expect(second).To(MatchError(ContainSubstring("not authenticated")))
		})
	})

	Describe("MergedFor", func() {
		BeforeEach(func() {
			r.onePage("jhoblitt/rgw-go",
				merged(10, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"),
				merged(11, "2026-12-03T10:00:00Z", "two at once\n\nTask: S1, S2\n"),
				merged(12, "2026-12-04T10:00:00Z", "a plan\n\nTask: none (plan)\n"),
			)
		})

		It("is every merged pull request whose trailer named the task", func() {
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedFor("S1")
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(HaveLen(2))
			Expect(got[0].String()).To(Equal("jhoblitt/rgw-go#10"))
			Expect(got[0].MergedAt).To(Equal(at("2026-12-02T10:00:00Z")))
			Expect(got[0].MergeCommit).NotTo(BeEmpty())
		})

		It("carries no body, because the forge does not keep the body as it stood at merge", func() {
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedFor("S1")
			Expect(err).NotTo(HaveOccurred())
			// task.Sync re-checks a body it is given against the trailer, and
			// a body read now is not the body at merge: handing it one would
			// be vouching for something this lookup cannot see.
			Expect(got[0].Body).To(BeEmpty())
		})

		It("answers nothing for a task no pull request named", func() {
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedFor("S9")
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty())
		})
	})

	// The forge does not serve a body's earlier revisions, so what a body
	// claimed at merge cannot be recovered -- but whether it CHANGED can be,
	// and that is what task.PR.Edited carries. The refusal itself is
	// task.Sync's: this answers for the pair, not for the judgment.
	Describe("what it says about edits to a body", func() {
		// editOf is the Edit the lookup reports for one pull request.
		editOf := func(prs ...listed) task.Edit {
			r.onePage("jhoblitt/rgw-go", prs...)
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())
			got, err := lookup.MergedFor("S1")
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(HaveLen(1), "the pull request is still attributed; the judgment is Sync's")
			return got[0].Edited
		}

		It("dates an edit made after the merge, which is what Sync refuses on", func() {
			got := editOf(editedAt(merged(60, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"),
				"2026-12-02T11:00:00Z"))
			Expect(got.Answered).To(BeTrue())
			Expect(got.At).To(BeTemporally("==", at("2026-12-02T11:00:00Z")))
		})

		It("dates an edit made before the merge, which is the ordinary flow", func() {
			got := editOf(editedAt(merged(62, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"),
				"2026-12-02T09:59:00Z"))
			Expect(got.Answered).To(BeTrue())
			Expect(got.At).To(BeTemporally("==", at("2026-12-02T09:59:00Z")))
		})

		// The pair exists for this difference, so it is asserted as a
		// difference rather than one case at a time: a lookup that never
		// looked must not spell its silence the way the forge spells "this
		// body has never been edited".
		It("tells a body the forge says was never edited from one it said nothing about", func() {
			never := editOf(nullEdit(merged(63, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n")))
			Expect(never.Answered).To(BeTrue(), "null is an answer: this body has never been edited")
			Expect(never.At).To(BeZero())

			silent := editOf(merged(64, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"))
			Expect(silent.Answered).To(BeFalse(), "a field the forge did not return is not an answer")
			Expect(silent.At).To(BeZero())

			// Both carry the zero time, and only the pair separates them. A
			// lone time field would hand the dangerous answer -- nobody asked
			// -- to every lookup as its zero value.
			Expect(never).NotTo(Equal(silent))
		})

		It("refuses an edit time the forge gave and this cannot read", func() {
			r.onePage("jhoblitt/rgw-go",
				editedAt(merged(65, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"),
					"last Tuesday"))
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			// Answering from a timestamp it could not parse would report a
			// body as unedited whenever the forge changed its format.
			_, err = lookup.MergedFor("S1")
			Expect(err).To(MatchError(ContainSubstring("last Tuesday")))
		})

		It("keeps a body edited after its merge out of the misnaming list, and carries it for Sync", func() {
			r.onePage("jhoblitt/rgw-go",
				editedAt(merged(69, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"),
					"2026-12-02T11:00:00Z"))
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			// It used to be reported as a merge this board could not
			// attribute. That finding is gone, and with it the reason: "the
			// body moved" contradicts nothing the board asserts. The skip is
			// still Sync's and the signal is EditedAfterMerge's.
			misnamed, err := lookup.MergedNamingUnknown()
			Expect(err).NotTo(HaveOccurred())
			Expect(misnamed).To(BeEmpty())

			edited, err := lookup.EditedAfterMerge()
			Expect(err).NotTo(HaveOccurred())
			Expect(edited).To(HaveLen(1))
			Expect(edited[0].String()).To(Equal("jhoblitt/rgw-go#69"))

			attributed, err := lookup.MergedFor("S1")
			Expect(err).NotTo(HaveOccurred())
			Expect(attributed).To(HaveLen(1))
		})

		It("names every pull request edited after its merge, as the signal beside the rule", func() {
			r.onePage("jhoblitt/rgw-go",
				editedAt(merged(66, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"),
					"2026-12-02T11:00:00Z"),
				editedAt(merged(67, "2026-12-02T10:00:00Z", "another\n\nTask: S2\n"),
					"2026-12-02T09:00:00Z"),
				nullEdit(merged(68, "2026-12-02T10:00:00Z", "a third\n")),
			)
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			// Sync refuses one at a time -- the first it meets ends the run --
			// so this is what says how many there are.
			edited, err := lookup.EditedAfterMerge()
			Expect(err).NotTo(HaveOccurred())
			Expect(edited).To(HaveLen(1))
			Expect(edited[0].String()).To(Equal("jhoblitt/rgw-go#66"))
		})
	})

	Describe("pagination", func() {
		It("reads every page, and attributes what the later ones hold", func() {
			r.byRepo["jhoblitt/rgw-go"] = [][]listed{
				{merged(70, "2026-12-02T10:00:00Z", "the first page\n\nTask: S1\n")},
				{merged(71, "2026-12-03T10:00:00Z", "the second\n\nTask: S2\n")},
			}
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			first, err := lookup.MergedFor("S1")
			Expect(err).NotTo(HaveOccurred())
			Expect(first).To(HaveLen(1))
			second, err := lookup.MergedFor("S2")
			Expect(err).NotTo(HaveOccurred())
			Expect(second).To(HaveLen(1))
			Expect(r.calls).To(HaveLen(2), "one call per page, and the pages are one repository's")
		})
	})

	Describe("MergedNamingUnknown", func() {
		It("is every merged pull request whose trailer names only ids this board does not hold", func() {
			r.onePage("jhoblitt/rgw-go",
				merged(20, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"),
				merged(21, "2026-12-02T11:00:00Z", "no trailer at all\n"),
				merged(22, "2026-12-02T12:00:00Z", "an id nothing declares\n\nTask: V99\n"),
				merged(23, "2026-12-02T13:00:00Z", "an answer\n\nTask: none (plan)\n"),
				merged(24, "2026-12-02T14:00:00Z", "a trailer that will not parse\n\nTask: none\n"),
				merged(25, "2026-12-02T15:00:00Z", "one real and one typo\n\nTask: S1, V99\n"),
			)
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedNamingUnknown()
			Expect(err).NotTo(HaveOccurred())
			var names []string
			for _, m := range got {
				names = append(names, m.PR.String())
			}
			// Only #22. The rest assert nothing this board can disagree with:
			// 20 names a task it holds; 21 names nothing, which is ordinary
			// and not a finding (owner, 2026-12-14); 23 says outright that it
			// was not task work; 24's trailer does not read, which the
			// pull-request check reports where the author can answer it and
			// which names no task here; and 25 names one task the board holds,
			// so the board already accounts for that merge.
			Expect(names).To(ConsistOf("jhoblitt/rgw-go#22"))
			Expect(got[0].Named).To(Equal([]string{"V99"}), "the ids a reader can act on")
		})

		It("reports no merge that names no task, which is the whole of the 2026-12-14 ruling", func() {
			// Eleven of the first consumer's merges are these -- the ones that
			// landed during the conversion itself -- and every one of them
			// used to be an error demanding evidence that could not exist.
			r.onePage("jhoblitt/rgw-go",
				merged(21, "2026-12-02T11:00:00Z", "a one-character typo fix\n"),
				merged(26, "2026-12-02T12:00:00Z", ""),
				merged(27, "2026-12-02T13:00:00Z", "reconfigure the repository's settings\n"),
			)
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedNamingUnknown()
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty())
		})

		It("reads nothing out of a Dependabot body, a machine having composed it", func() {
			// The shape the live API returns, verified against
			// jhoblitt/rgw-go#733, #745 and #746: typed Bot, and the login is
			// the bare slug. A changelog line that begins `task:` is a release
			// note and not a claim, and 32 of these merged in the window the
			// first consumer adopts on.
			bot := merged(30, "2026-12-02T10:00:00Z", "bump something\n\nTask: V99\n")
			bot.Author = map[string]any{"__typename": "Bot", "login": "dependabot"}
			older := merged(31, "2026-12-02T11:00:00Z", "bump something older\n\nTask: V99\n")
			older.Author = map[string]any{"__typename": "Bot", "login": "dependabot-preview"}
			r.onePage("jhoblitt/rgw-go", bot, older)
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedNamingUnknown()
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty())
		})

		It("reads every other app's body, whatever the forge types it", func() {
			// Bot is what makes the bare slug readable as an App at all; it
			// is not itself a reason to leave a body unread, which is
			// dependabot's and not every app a repository installs.
			renovate := merged(33, "2026-12-02T10:00:00Z", "bump something\n\nTask: V99\n")
			renovate.Author = map[string]any{"__typename": "Bot", "login": "renovate"}
			r.onePage("jhoblitt/rgw-go", renovate)
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedNamingUnknown()
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(HaveLen(1))
			Expect(got[0].PR.String()).To(Equal("jhoblitt/rgw-go#33"))
		})

		It("falls back to the login where the forge states no type at all", func() {
			// Not a shape GitHub returns, since the query asks for
			// __typename -- it is what a schema change or an answer from
			// something that is not GitHub looks like. The fallback accepts
			// only the spellings a person's account cannot hold, so #35's body
			// goes unread and #34's is read.
			spelled := merged(34, "2026-12-02T10:00:00Z", "bump something\n\nTask: V99\n")
			spelled.Author = map[string]any{"login": "dependabot[bot]"}
			bare := merged(35, "2026-12-02T11:00:00Z", "bump something else\n\nTask: V99\n")
			bare.Author = map[string]any{"login": "dependabot"}
			r.onePage("jhoblitt/rgw-go", spelled, bare)
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedNamingUnknown()
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(HaveLen(1))
			Expect(got[0].PR.String()).To(Equal("jhoblitt/rgw-go#35"))
		})

		It("reads the body of a human account named for the bot, which is not the bot", func() {
			// The name is as available to a person as any other unregistered
			// one, and the type is what says this is not the App: a human's
			// author is a User, and leaving a body unread needs a Bot.
			impostor := merged(32, "2026-12-02T10:00:00Z", "bump something\n\nTask: V99\n")
			impostor.Author = map[string]any{"__typename": "User", "login": "dependabot"}
			r.onePage("jhoblitt/rgw-go", nullEdit(impostor))
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedNamingUnknown()
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(HaveLen(1))
			Expect(got[0].PR.String()).To(Equal("jhoblitt/rgw-go#32"))
		})

		It("leaves out a pull request that merged at or before the boundary", func() {
			r.onePage("jhoblitt/rgw-go",
				merged(40, boundary, "exactly at the boundary\n\nTask: V99\n"),
				merged(41, "2026-11-30T10:00:00Z", "before it\n\nTask: V99\n"),
				merged(42, "2026-12-02T10:00:00Z", "after it\n\nTask: V99\n"),
			)
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedNamingUnknown()
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(HaveLen(1))
			Expect(got[0].PR.String()).To(Equal("jhoblitt/rgw-go#42"))
		})
	})

	Describe("what it refuses", func() {
		It("refuses a list the forge may have truncated", func() {
			var many []listed
			for i := range forge.Limit {
				many = append(many, merged(i+1, "2026-12-02T10:00:00Z", "a change\n"))
			}
			r.onePage("jhoblitt/rgw-go", many...)
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			// A list read as complete when it is not is the silent pass the
			// whole reconciliation exists to prevent.
			_, err = lookup.MergedNamingUnknown()
			Expect(err).To(MatchError(ContainSubstring("truncated")))
		})

		It("refuses a merged pull request the forge could not date", func() {
			r.onePage("jhoblitt/rgw-go", merged(50, "", "a change\n"))
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			_, err = lookup.MergedNamingUnknown()
			Expect(err).To(MatchError(ContainSubstring("when")))
		})

		It("refuses a repository that is not owner/repo", func() {
			_, err := forge.New(forge.Options{
				Repos: []string{"rgw-go"},
				Since: at(boundary),
				Run:   r.run,
			})
			Expect(err).To(MatchError(ContainSubstring("owner/repo")))
		})

		It("refuses a lookup with no repository to ask about", func() {
			_, err := forge.New(forge.Options{Since: at(boundary), Run: r.run})
			Expect(err).To(MatchError(ContainSubstring("repository")))
		})

		It("refuses a lookup with no boundary, which would answer for every merge ever", func() {
			_, err := forge.New(forge.Options{Repos: []string{"jhoblitt/rgw-go"}, Run: r.run})
			Expect(err).To(MatchError(ContainSubstring("boundary")))
		})
	})

	It("is a task.PRLookup", func() {
		lookup, err := build()
		Expect(err).NotTo(HaveOccurred())
		var _ task.PRLookup = lookup
	})
})
