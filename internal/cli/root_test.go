package cli_test

import (
	"bytes"
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/jhoblitt/pitmaster/internal/cli"
)

var _ = Describe("Run", func() {
	var stdout, stderr bytes.Buffer

	BeforeEach(func() {
		stdout.Reset()
		stderr.Reset()
	})

	It("writes the name it was given on stdout", func() {
		err := cli.Run(context.Background(), []string{"--name", "pit"}, bytes.NewReader(nil), &stdout, &stderr)
		Expect(err).NotTo(HaveOccurred())
		Expect(stdout.String()).To(Equal("hello, pit\n"))
	})

	// The scaffold rendered SetEnvPrefix("PITMASTER_"), which viper turns into
	// PITMASTER__NAME because it appends its own separator. This pins the
	// single-underscore form so the prefix cannot regress unnoticed.
	It("reads a value from a single-underscore PITMASTER_ variable", func() {
		GinkgoT().Setenv("PITMASTER_NAME", "from-env")
		err := cli.Run(context.Background(), nil, bytes.NewReader(nil), &stdout, &stderr)
		Expect(err).NotTo(HaveOccurred())
		Expect(stdout.String()).To(Equal("hello, from-env\n"))
	})

	It("refuses a log format it does not implement", func() {
		err := cli.Run(context.Background(), []string{"--log-format", "yaml"}, bytes.NewReader(nil), &stdout, &stderr)
		Expect(err).To(MatchError(ContainSubstring("unknown log format")))
	})
})
