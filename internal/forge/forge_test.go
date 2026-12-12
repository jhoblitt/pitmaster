package forge_test

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/forge"
	"github.com/jhoblitt/pitmaster/internal/task"
)

// listed is one pull request as gh reports it, which is the only shape this
// package parses.
type listed struct {
	Number      int            `json:"number"`
	Body        string         `json:"body"`
	MergedAt    string         `json:"mergedAt"`
	MergeCommit map[string]any `json:"mergeCommit"`
	Author      map[string]any `json:"author"`
}

func merged(number int, mergedAt, body string) listed {
	return listed{
		Number:      number,
		Body:        body,
		MergedAt:    mergedAt,
		MergeCommit: map[string]any{"oid": strings.Repeat("a", 39) + string(rune('0'+number%10))},
		Author:      map[string]any{"login": "jhoblitt", "is_bot": false},
	}
}

// runner answers one gh invocation per repository from a seeded table, and
// records every call so a spec can assert how many were made.
type runner struct {
	byRepo map[string][]listed
	calls  [][]string
	fail   error
}

func (r *runner) run(args ...string) ([]byte, error) {
	r.calls = append(r.calls, args)
	if r.fail != nil {
		return nil, r.fail
	}
	repo := ""
	for i, a := range args {
		if a == "--repo" && i+1 < len(args) {
			repo = args[i+1]
		}
	}
	data, err := json.Marshal(r.byRepo[repo])
	Expect(err).NotTo(HaveOccurred())
	return data, nil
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
		r = &runner{byRepo: map[string][]listed{}}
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
			r.byRepo["jhoblitt/rgw-go"] = []listed{
				merged(1, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"),
				merged(2, "2026-12-03T10:00:00Z", "another\n\nTask: S2\n"),
			}
			r.byRepo["jhoblitt/ceph"] = []listed{
				merged(3, "2026-12-04T10:00:00Z", "a test\n\nTask: S1\n"),
			}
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
			_, err = lookup.MergedWithoutTask()
			Expect(err).NotTo(HaveOccurred())

			Expect(r.calls).To(HaveLen(2), "one call per repository and no more")
		})

		It("reports the failure to every caller rather than reading as an empty forge", func() {
			r.fail = errors.New("gh: not authenticated")
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			_, first := lookup.MergedFor("S1")
			Expect(first).To(MatchError(ContainSubstring("not authenticated")))
			_, second := lookup.MergedWithoutTask()
			Expect(second).To(MatchError(ContainSubstring("not authenticated")))
		})
	})

	Describe("MergedFor", func() {
		BeforeEach(func() {
			r.byRepo["jhoblitt/rgw-go"] = []listed{
				merged(10, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"),
				merged(11, "2026-12-03T10:00:00Z", "two at once\n\nTask: S1, S2\n"),
				merged(12, "2026-12-04T10:00:00Z", "a plan\n\nTask: none (plan)\n"),
			}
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

	Describe("MergedWithoutTask", func() {
		It("is every merged pull request this board cannot attribute", func() {
			r.byRepo["jhoblitt/rgw-go"] = []listed{
				merged(20, "2026-12-02T10:00:00Z", "a change\n\nTask: S1\n"),
				merged(21, "2026-12-02T11:00:00Z", "no trailer at all\n"),
				merged(22, "2026-12-02T12:00:00Z", "an id nothing declares\n\nTask: V99\n"),
				merged(23, "2026-12-02T13:00:00Z", "an answer\n\nTask: none (plan)\n"),
				merged(24, "2026-12-02T14:00:00Z", "a trailer that will not parse\n\nTask: none\n"),
			}
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedWithoutTask()
			Expect(err).NotTo(HaveOccurred())
			var names []string
			for _, pr := range got {
				names = append(names, pr.String())
			}
			// 20 names a task, and 23 answers none with the category of the
			// work it did, which is a recorded answer and not an omission.
			Expect(names).To(ConsistOf(
				"jhoblitt/rgw-go#21", "jhoblitt/rgw-go#22", "jhoblitt/rgw-go#24"))
		})

		It("treats a Dependabot pull request as the dependency work it is", func() {
			bot := merged(30, "2026-12-02T10:00:00Z", "bump something\n")
			bot.Author = map[string]any{"login": "app/dependabot", "is_bot": true}
			other := merged(31, "2026-12-02T10:00:00Z", "bump something else\n")
			other.Author = map[string]any{"login": "dependabot[bot]", "is_bot": true}
			r.byRepo["jhoblitt/rgw-go"] = []listed{bot, other}
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			// Dependabot cannot write a trailer, and 32 of its pull requests
			// merged in the window the first consumer adopts on.
			got, err := lookup.MergedWithoutTask()
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty())
		})

		It("leaves out a pull request that merged at or before the boundary", func() {
			r.byRepo["jhoblitt/rgw-go"] = []listed{
				merged(40, boundary, "exactly at the boundary\n"),
				merged(41, "2026-11-30T10:00:00Z", "before it\n"),
				merged(42, "2026-12-02T10:00:00Z", "after it\n"),
			}
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			got, err := lookup.MergedWithoutTask()
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(HaveLen(1))
			Expect(got[0].String()).To(Equal("jhoblitt/rgw-go#42"))
		})
	})

	Describe("what it refuses", func() {
		It("refuses a list the forge may have truncated", func() {
			var many []listed
			for i := range forge.Limit {
				many = append(many, merged(i+1, "2026-12-02T10:00:00Z", "a change\n"))
			}
			r.byRepo["jhoblitt/rgw-go"] = many
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			// A list read as complete when it is not is the silent pass the
			// whole reconciliation exists to prevent.
			_, err = lookup.MergedWithoutTask()
			Expect(err).To(MatchError(ContainSubstring("truncated")))
		})

		It("refuses a merged pull request the forge could not date", func() {
			r.byRepo["jhoblitt/rgw-go"] = []listed{merged(50, "", "a change\n")}
			lookup, err := build()
			Expect(err).NotTo(HaveOccurred())

			_, err = lookup.MergedWithoutTask()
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
