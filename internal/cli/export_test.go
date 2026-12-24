package cli

import "io"

// ColorFor is colorFor, for the specs: what it decides turns on a terminal,
// which no spec has to hand it.
func ColorFor(when string, terminal bool, env func(string) string) (bool, error) {
	return colorFor(when, terminal, env)
}

// IsTerminal is isTerminal, which the command tree asks only of the writer it
// was handed, and the specs hand it a buffer.
func IsTerminal(w io.Writer) bool { return isTerminal(w) }
