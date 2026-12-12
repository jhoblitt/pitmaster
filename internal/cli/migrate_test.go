package cli_test

import (
	"encoding/json"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// The migration's inputs are read from a working tree rather than a ref, so
// they are plain files beside the tracked repository.
const (
	// S1 is finished and corroborated, S2 is under way, and S0 is in neither
	// list: the three answers the hand records can give.
	handRecords = "# what was kept by hand\n" +
		"S1 done\n" +
		"S2 busy\n"

	ledgerRecords = "# the ledger\n" +
		"- Task S1: MERGED #42 at 65a21c3 (the suite was green).\n"

	// The reviewed table: the history sync cannot derive, because no body of
	// these pull requests ever carried a trailer.
	shipmentTable = "- task: S2\n" +
		"  pr: jhoblitt/rgw-go#42\n" +
		"  merge_commit: 0123456789abcdef0123456789abcdef01234567\n" +
		"  branch: task-s2\n"
)

const migrationBoundary = "2026-12-01T00:00:00Z"

var _ = Describe("migrate", func() {
	var (
		repo   string
		inputs string
		at     []string
	)

	BeforeEach(func() {
		repo = trackedRepo()
		// The plan files the migration seeds from are the tracked
		// repository's own working tree, which is where it reads them.
		inputs = repo
		writeFixture(inputs, "records/hand.txt", handRecords)
		writeFixture(inputs, "records/ledgers/progress.md", ledgerRecords)
		writeFixture(inputs, "records/shipments.yml", shipmentTable)
		at = []string{"--repo", repo, "--ref", "main", "--log-level", "error"}
	})

	// args is a migration of the fixture, with whatever the spec adds.
	args := func(rest ...string) []string {
		return append(append([]string{}, at...), append([]string{
			"migrate",
			"--plans", inputs + "/plans",
			"--hand", inputs + "/records/hand.txt",
			"--ledgers", inputs + "/records/ledgers",
			"--since", migrationBoundary,
		}, rest...)...)
	}

	// board is the board as JSON after whatever the spec did.
	board := func() task.Board {
		got := invoke(append(append([]string{}, at...), "status", "--format", "json")...)
		Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
		var parsed task.Board
		Expect(json.Unmarshal([]byte(got.stdout), &parsed)).To(Succeed())
		return parsed
	}

	// events is every event the log holds.
	events := func() []task.Event {
		l, err := task.OpenLog(repo, task.BranchRef(task.DefaultBranch))
		Expect(err).NotTo(HaveOccurred())
		held, err := l.Read()
		Expect(err).NotTo(HaveOccurred())
		return held
	}

	Describe("--dry-run", func() {
		It("prints what it would write and writes nothing", func() {
			got := invoke(args("--dry-run")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
			Expect(got.stdout).To(ContainSubstring("the adoption boundary is " + migrationBoundary))
			Expect(got.stdout).To(ContainSubstring("would write"))
			// S0 and S2 are registered; S1 is closed, and a close enters a
			// task the log never registered.
			Expect(got.stdout).To(MatchRegexp(`2 registered`))
			Expect(got.stdout).To(MatchRegexp(`1 closed at adoption`))

			// The log is append-only, so the read is how this is reviewed.
			Expect(git(repo, "branch", "--list", task.DefaultBranch)).To(BeEmpty())
		})

		It("names the tasks nothing on record says anything about", func() {
			got := invoke(args("--dry-run")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.stdout).To(ContainSubstring("unrecorded S0"))
		})
	})

	Describe("a run", func() {
		It("pins the adoption boundary as the log's first event", func() {
			got := invoke(args()...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)

			held := events()
			Expect(held).NotTo(BeEmpty())
			// Without this event nothing bounds the omission check, and every
			// pull request the repository ever merged is work the records
			// cannot account for.
			Expect(held[0].Kind).To(Equal(task.Adoption))
			Expect(held[0].Reason).To(Equal(migrationBoundary))
			Expect(held[0].Actor).To(Equal(task.MigrationActor))
		})

		It("leaves the board reading what the records said", func() {
			Expect(invoke(args()...).code).To(Equal(0))

			got := board()
			Expect(got.Totals.Done).To(Equal(1), "S1 was finished before the log existed")
			Expect(got.Totals.Unregistered).To(Equal(0), "every task the plans declare is on the board")
			Expect(got.Totals.Tasks).To(Equal(3))
		})

		It("states what vouches for each close", func() {
			Expect(invoke(args()...).code).To(Equal(0))

			var closes []task.Event
			for _, e := range events() {
				if e.Kind == task.ClosedAtAdoption {
					closes = append(closes, e)
				}
			}
			Expect(closes).To(HaveLen(1))
			Expect(closes[0].Task).To(Equal("S1"))
			Expect(closes[0].Reason).To(ContainSubstring("records the merged pull request"))
		})

		It("recovers the reviewed table's shipments, through sync", func() {
			Expect(invoke(args("--shipments", inputs+"/records/shipments.yml")...).code).To(Equal(0))

			Expect(board().Totals.Shipped).To(Equal(1), "S2 merged and nobody has accepted it")
			var shipped []task.Event
			for _, e := range events() {
				if e.Kind == task.Shipped {
					shipped = append(shipped, e)
				}
			}
			Expect(shipped).To(HaveLen(1))
			Expect(shipped[0].Actor).To(Equal(task.SyncActor), "sync is the only writer of a shipment")
			Expect(shipped[0].Reason).To(ContainSubstring("jhoblitt/rgw-go#42"))
			Expect(shipped[0].Reason).To(ContainSubstring("0123456789abcdef0123456789abcdef01234567"))
			// The row travels the one path that writes a shipment by standing
			// in for a body, and it must not pass as one: the reason says
			// where the attribution came from and names the file, so a reader
			// of the log can tell a row-sourced shipment from a trailer's.
			Expect(shipped[0].Reason).To(ContainSubstring("attributed by the migration's reviewed shipment table"))
			Expect(shipped[0].Reason).To(ContainSubstring("records/shipments.yml"))
		})

		It("leaves the boundary where the later verbs find it without being told", func() {
			Expect(invoke(args()...).code).To(Equal(0))
			stubGH(noMerges)

			// No --since: the boundary is the one the migration pinned, which
			// is the whole reason that event is written.
			got := invoke(append(append([]string{}, at...),
				"reconcile", "--forge", "jhoblitt/rgw-go")...)
			Expect(got.err).NotTo(HaveOccurred(), "stderr: %s", got.stderr)
			Expect(got.code).To(Equal(0))
		})

		It("refuses a second run, which would pin a second boundary", func() {
			Expect(invoke(args()...).code).To(Equal(0))
			before := git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))

			got := invoke(args()...)
			Expect(got.code).To(Equal(1), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("already holds"))
			Expect(git(repo, "rev-parse", task.BranchRef(task.DefaultBranch))).To(Equal(before),
				"a refused migration writes nothing")
		})

		It("refuses a log that holds events the migration did not write", func() {
			Expect(invoke(append(append([]string{}, at...),
				"--actor", "the owner", "register", "V42", "a title")...).code).To(Equal(0))

			got := invoke(args()...)
			Expect(got.code).To(Equal(1), "error: %v", got.err)
		})
	})

	Describe("what it refuses to start on", func() {
		DescribeTable("exits 2 on a call it cannot act on",
			func(rest ...string) {
				got := invoke(append(append([]string{}, at...), append([]string{"migrate"}, rest...)...)...)
				Expect(got.code).To(Equal(2), "error: %v", got.err)
			},
			Entry("no plan directory",
				"--hand", "h", "--ledgers", "l", "--since", migrationBoundary),
			Entry("no hand records",
				"--plans", "p", "--ledgers", "l", "--since", migrationBoundary),
			Entry("no ledgers",
				"--plans", "p", "--hand", "h", "--since", migrationBoundary),
			Entry("no boundary, without which nothing bounds the omission check",
				"--plans", "p", "--hand", "h", "--ledgers", "l"),
		)

		It("exits 2 on a boundary that is not an RFC 3339 time", func() {
			got := invoke(args("--since", "last Tuesday")...)
			Expect(got.code).To(Equal(2), "error: %v", got.err)
			Expect(got.err.Error()).To(ContainSubstring("RFC 3339"))
		})

		It("refuses a shipment table with a row that does not say what it has to", func() {
			writeFixture(inputs, "records/bad.yml", strings.ReplaceAll(shipmentTable, "0123456789abcdef0123456789abcdef01234567", "0123456"))

			got := invoke(args("--shipments", inputs+"/records/bad.yml")...)
			Expect(got.code).NotTo(Equal(0))
			Expect(got.err.Error()).To(ContainSubstring("merge commit"))
			Expect(git(repo, "branch", "--list", task.DefaultBranch)).To(BeEmpty(),
				"a table that does not parse is a refusal to run, not a report")
		})
	})
})
