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
	// write (plan, "Global Constraints"; log.go, ErrLostRace) -- and an init
	// in a copy that has heard of a published board (log.go, ErrUntaken).
	ExitRefused = 1

	// ExitUsage is a call nobody could have meant: a verb or flag this
	// binary does not have, a flag value no verb implements, a missing
	// argument, a --force with no reason, a --force on an act the gate
	// refused nothing about.
	ExitUsage = 2

	// ExitError is everything else: the log is missing or diverged, it holds
	// a commit pitmaster did not write, the ref does not exist, git failed, a
	// file would not read. The foreign commit belongs here and not in
	// ExitRefused for the reason the rest of them do -- it is the tool unable
	// to act on the log at all, not the board's answer about a task, and no
	// force covers it (task/log.go, remedy). It is kept apart
	// from ExitRefused because "the tool says no" and "the tool could not
	// look" are different answers, and a caller that cannot tell them apart
	// reads a broken checkout as a board with nothing on it.
	ExitError = 3
)

// usageError marks an error as a mistake in the call as it was typed: a verb,
// an argument, a flag, or a flag's value. Run answers one with the usage of
// the command the call reached, since how that command is called is what the
// caller got wrong. It carries the error it wraps and adds nothing to the
// message: what a usage error says is already in the sentence that reports it.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// usagef reports a call that was typed wrong.
func usagef(format string, a ...any) error {
	return usageError{err: fmt.Errorf(format, a...)}
}

// typedWrong reports whether err is a call that was typed wrong, wherever in
// its chain that was said.
func typedWrong(err error) bool {
	var usage usageError
	return errors.As(err, &usage)
}

// rejectedError marks an error as a call that was typed right and states
// something pitmaster will not take: a file that does not read, a criterion
// its task already declares. It exits as a usage error does and Run prints no
// usage for it, because the usage describes the command line, and neither the
// file nor the board is on it.
//
// It is this layer's counterpart of task.ErrRejected, and a marker of its own
// for the reason refusedError is one: that sentinel's sentence -- "the board
// will not take that" -- would be in front of an error about a file no board
// has been shown.
type rejectedError struct{ err error }

func (e rejectedError) Error() string { return e.err.Error() }
func (e rejectedError) Unwrap() error { return e.err }

// rejectionf reports a call that states something pitmaster will not take.
func rejectionf(format string, a ...any) error {
	return rejectedError{err: fmt.Errorf(format, a...)}
}

// refusedError marks an error as the tool's considered no, for the two verbs
// whose refusal is not a gate's: a reconciliation that found the records and
// the repository disagreeing, and a check that read a pull request the merge
// gate does not accept.
//
// It is a marker of its own rather than a wrap of task.ErrRefused because
// that sentence -- "the gate refused" -- would be in front of a refusal no
// gate made. The code is the same, which is the point: a caller asks what
// happened, not which part of the program said so.
type refusedError struct{ err error }

func (e refusedError) Error() string { return e.err.Error() }
func (e refusedError) Unwrap() error { return e.err }

// refusalf reports the tool's considered no.
func refusalf(format string, a ...any) error {
	return refusedError{err: fmt.Errorf(format, a...)}
}

// ExitCode is the status main exits with for an error Run returned, and the
// whole of the contract above. A nil error is ExitOK.
//
// It is exported because it is the contract: main maps with it, and the specs
// assert the code a call produces rather than the error a reader of the specs
// would have to map by hand.
func ExitCode(err error) int {
	var (
		usage    usageError
		rejected rejectedError
		refused  refusedError
	)
	switch {
	case err == nil:
		return ExitOK
	case errors.As(err, &usage), errors.As(err, &rejected):
		return ExitUsage
	case errors.As(err, &refused):
		return ExitRefused
	// An untaken log is a refusal and not ExitError, although a verb that finds
	// no log there exits with that: init could look, found the board it was
	// asked to create, and says no.
	case errors.Is(err, task.ErrRefused), errors.Is(err, task.ErrLostRace), errors.Is(err, task.ErrUntaken):
		return ExitRefused
	// A change the board will not take is the call being malformed: a
	// duplicate id, a dependency on a task nothing declares, evidence naming a
	// criterion that does not exist. It is not a gate saying no and not
	// pitmaster failing to carry the call out (task/board.go, ErrRejected).
	//
	// A --force on an act nothing was refused about is the same answer for the
	// same reason: a gate that said nothing cannot have been overridden, so it
	// is the call being wrong rather than the board's answer about a task
	// (task/gate.go, ErrNothingToForce).
	case errors.Is(err, task.ErrRejected), errors.Is(err, task.ErrNothingToForce):
		return ExitUsage
	default:
		return ExitError
	}
}
