// Command pitmaster: track task state in a git-backed event log
//
// Managed by go-conventions (references/layout.md owns the main shape), with
// one departure it records: run returns the exit code the contract in
// internal/cli/exit.go defines rather than a flat 1, because a script has to
// tell a gate's refusal from a call it got wrong.
//
// Usage:
//
//	pitmaster init                      create the event log branch
//	pitmaster add <id> <title>          put a task on the board
//	pitmaster depend <id> --on <other>  make it wait for another
//	pitmaster criteria <id> --name N --text T  say what finishing it means
//	pitmaster tag <id> k=v              label it; untag <id> <key> unlabels
//	pitmaster start <id>                start it, and print its brief
//	pitmaster stop <id> --reason R      give the claim up
//	pitmaster record <id> -f <file>     answer a criterion, and go on working
//	pitmaster close <id> [-f <file>]    accept it against its criteria
//	pitmaster retract <id> --reason R   withdraw an acceptance
//	pitmaster force <id> --overrides N --reason R
//	pitmaster status [--output yaml] [--tag k=v] [--group-by TAG]
//	pitmaster show <id> [--spec]        print one task as YAML, read-only
//	pitmaster push                      publish the log to the remote
//	pitmaster sync --forge owner/repo   record what has merged
//	pitmaster reconcile --forge owner/repo
//	pitmaster check --body <file|->     judge one pull request's body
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
