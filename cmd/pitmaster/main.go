// Command pitmaster: track task state in a git-backed event log
//
// Managed by go-conventions (references/layout.md owns the main shape), with
// one departure it records: run returns the exit code the contract in
// internal/cli/exit.go defines rather than a flat 1, because a script has to
// tell a gate's refusal from a call it got wrong.
//
// Usage:
//
//	pitmaster register <id> <title>     put a task on the board
//	pitmaster claim <id>                start it, and print its brief
//	pitmaster unclaim <id> --reason R   give the claim up
//	pitmaster close <id> --evidence E   accept it against its criteria
//	pitmaster retract <id> --reason R   withdraw an acceptance
//	pitmaster force <claim|close> <id> --reason R --overrides N
//	pitmaster status [--format json] [--audit] [--unit U]
//	pitmaster show <id>                 print one task's brief, read-only
//	pitmaster push                      publish the log to the remote
//	pitmaster sync --forge owner/repo   record what has merged
//	pitmaster reconcile --forge owner/repo
//	pitmaster check --body <file|->     judge one pull request's body
//	pitmaster migrate --plans D --hand F --ledgers D --since T [--dry-run]
//
// Exit codes: 0 did it, 1 refused -- a gate, a reconciliation that found the
// records and the repository disagreeing, a check that failed a pull request
// -- 2 the call was malformed, 3 pitmaster could not carry it out.
//
// Run the built binary, never `go run`: a build takes a slot in a four-slot
// host-wide semaphore, so a status read behind `go run` queues behind
// whatever is compiling. `make build` links it into bin/pitmaster.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/jhoblitt/pitmaster/internal/cli"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := cli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pitmaster:", err)
	}
	return cli.ExitCode(err)
}
