package cli

import (
	"errors"
	"fmt"

	"github.com/jhoblitt/pitmaster/internal/task"
)

// The exit codes are the part of this tool a script depends on, and they are
// documented and tested because no surveyed tool documents one (design, "Exit
// codes").
//
// The distinction that matters is between a refusal and a usage error. A
// refusal is a real answer -- the tool says no, and the board is why -- and a
// usage error is the caller having asked for something that is not a question.
// A script that cannot tell them apart retries the one it should report and
// reports the one it should fix.
//
// The gates already keep the two apart: a refusal is wrapped in
// task.ErrRefused, while a call that does not say which task it is about, or
// names a gate this binary does not have, is a plain error, and gate.go says
// outright that answering that with ErrRefused "would put a typo on the
// footing the exit-code contract keeps for an unmet gate". This layer must
// not flatten that, so the malformed call is caught here, before a gate sees
// it, and reported as ExitUsage.
const (
	// ExitOK is a verb that did what it was asked.
	ExitOK = 0

	// ExitRefused is a gate that would not act: an unmet dependency, no
	// criteria, a claim somebody else holds, evidence that does not answer
	// the criteria -- and a lost race, which is the log having moved under a
	// decision and is answered by reading it again, never by retrying the
	// write (plan, "Global Constraints"; log.go, ErrLostRace).
	ExitRefused = 1

	// ExitUsage is a call nobody could have meant: a verb or flag this
	// binary does not have, a flag value no verb implements, a missing
	// argument, a force naming neither a reason nor a refusal.
	ExitUsage = 2

	// ExitError is everything else: the log is missing or diverged, the ref
	// does not exist, git failed, a file would not read. It is kept apart
	// from ExitRefused because "the tool says no" and "the tool could not
	// look" are different answers, and a caller that cannot tell them apart
	// reads a broken checkout as a board with nothing on it.
	ExitError = 3
)

// usageError marks an error as the caller's mistake rather than an answer.
// It carries the error it wraps and adds nothing to the message: what a
// usage error says is already in the sentence that reports it.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// usagef reports a malformed call.
func usagef(format string, a ...any) error {
	return usageError{err: fmt.Errorf(format, a...)}
}

// ExitCode is the status main exits with for an error Run returned, and the
// whole of the contract above. A nil error is ExitOK.
//
// It is exported because it is the contract: main maps with it, and the specs
// assert the code a call produces rather than the error a reader of the specs
// would have to map by hand.
func ExitCode(err error) int {
	var usage usageError
	switch {
	case err == nil:
		return ExitOK
	case errors.As(err, &usage):
		return ExitUsage
	case errors.Is(err, task.ErrRefused), errors.Is(err, task.ErrLostRace):
		return ExitRefused
	default:
		return ExitError
	}
}
