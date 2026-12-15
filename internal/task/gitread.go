package task

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Every git operation here shells out rather than linking a git library: the
// repository may be a worktree, a bare clone or an alternate, and git itself
// is the only implementation that agrees with the git the rest of the tool
// runs. It is also where the compare-and-swap an append rests on lives, as
// git's own update-ref.

// The log's commits are the tool's own: the actor a gate decision was made by
// is a field of the event, and an identity taken from whatever shell happened
// to run the binary would say less than that and differ between the agents.
const (
	commitAuthor = "pitmaster"
	commitEmail  = "pitmaster@pitmaster.invalid"
)

// gitCmd builds one git command to run in repo. The identity is set for every
// call rather than for the commits alone: commit-tree refuses to run without
// one, and a single environment for every call keeps the policy in one place.
//
// The context is built here because LoadConfig and LoadDefs take none: their
// signatures are this package's contract with its callers. This is the one
// place a caller's context would be threaded to, and a context-taking form of
// those two is the whole of that change.
func gitCmd(repo string, args ...string) *exec.Cmd {
	//nolint:gosec // the program is a literal and every argument is passed as
	// its own argv element, so nothing here reaches a shell.
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", repo}, args...)...)
	cmd.Env = append(cmd.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME="+commitAuthor,
		"GIT_AUTHOR_EMAIL="+commitEmail,
		"GIT_COMMITTER_NAME="+commitAuthor,
		"GIT_COMMITTER_EMAIL="+commitEmail,
	)
	return cmd
}

// hermetic strips the caller's git configuration from cmd, so that a load
// reads the same tree whoever runs it: a global hook, a template directory or
// a pager configured on the host must not change what a definition says.
//
// The commands that reach a remote are the exception and keep it, which is
// why this is applied per command rather than in gitCmd: credentials, a
// helper, an insteadOf rewrite and a proxy all live in the configuration, and
// a push that cannot read it fails for a reason that has nothing to do with
// the log.
func hermetic(cmd *exec.Cmd) *exec.Cmd {
	cmd.Env = append(cmd.Env,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
	)
	return cmd
}

// run runs cmd and returns its standard output, putting its standard error
// into the message of any failure. The error wraps exec's own, so a caller
// that cares about the exit status can reach it.
func run(cmd *exec.Cmd) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s",
			strings.Join(cmd.Args[1:], " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// git runs one git command in repo and returns its standard output.
func git(repo string, args ...string) ([]byte, error) {
	return run(hermetic(gitCmd(repo, args...)))
}

// gitIn is git with input on standard input, which the plumbing that writes
// objects reads its work from: hash-object and mktree both take theirs there.
func gitIn(repo string, stdin []byte, args ...string) ([]byte, error) {
	cmd := hermetic(gitCmd(repo, args...))
	cmd.Stdin = bytes.NewReader(stdin)
	return run(cmd)
}

// gitNo is the exit git's plumbing spells "no" with: rev-parse --verify
// --quiet for a name the repository cannot resolve, merge-base --is-ancestor
// for no. It is a constant and not a parameter because all three callers' is
// the same, and a knob nothing varies is one a reader has to check every call
// site to trust.
const gitNo = 1

// gitExpect runs git where that one non-zero exit is an answer rather than a
// failure, and reports whether that is the exit it got. Any other non-zero
// exit is still a failure, which is what keeps "the answer is no" apart from
// "the repository could not be read" -- the distinction the exit-code contract
// is built on (cli/exit.go).
func gitExpect(repo string, args ...string) (matched bool, out []byte, err error) {
	out, err = git(repo, args...)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == gitNo {
			return true, nil, nil
		}
		return false, nil, err
	}
	return false, out, nil
}

// gitNet runs one git command that reaches a remote, which is why it is the
// one form that keeps the host's git configuration: see hermetic.
func gitNet(repo string, args ...string) ([]byte, error) {
	return run(gitCmd(repo, args...))
}
