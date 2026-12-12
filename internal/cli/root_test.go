package cli_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("the root command", func() {
	It("reports its build identity", func() {
		got := invoke("--version")
		Expect(got.err).NotTo(HaveOccurred())
		Expect(got.code).To(Equal(0))
	})

	// The scaffold rendered SetEnvPrefix("PITMASTER_"), which viper turns into
	// PITMASTER__BRANCH because it appends its own separator. This pins the
	// single-underscore form so the prefix cannot regress unnoticed, and it
	// pins it on a value whose effect is visible: the branch a read could not
	// find is named in the refusal to print a board for it.
	It("reads a value from a single-underscore PITMASTER_ variable", func() {
		repo := trackedRepo()
		GinkgoT().Setenv("PITMASTER_BRANCH", "no-such-log")

		got := invoke("--repo", repo, "--ref", "main", "--log-level", "error", "status")
		Expect(got.err).To(HaveOccurred())
		Expect(got.err.Error()).To(ContainSubstring("refs/heads/no-such-log"))
	})

	It("refuses a log format it does not implement, as a usage error", func() {
		got := invoke("--log-format", "yaml", "status")
		Expect(got.err).To(MatchError(ContainSubstring("unknown log format")))
		Expect(got.code).To(Equal(2))
	})

	It("refuses a log level it does not implement, as a usage error", func() {
		got := invoke("--log-level", "chatty", "status")
		Expect(got.err).To(HaveOccurred())
		Expect(got.code).To(Equal(2))
	})
})
