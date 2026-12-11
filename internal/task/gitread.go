package task

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// ErrNotInTree reports a path the named tree does not hold.
var ErrNotInTree = errors.New("the tree does not hold that path")

// Definitions and the config are read from a ref through git plumbing, never
// from the working tree. A working tree decides against whatever happens to
// be checked out in it, which in practice runs many commits behind the branch
// the rest of the tool is reasoning about, so a filesystem read would gate a
// task on a stale graph and nothing would say so.
//
// Both helpers below shell out rather than linking a git library: the
// repository may be a worktree, a bare clone or an alternate, and git itself
// is the only implementation that agrees with the git the rest of the tool
// runs.

// treePaths lists every blob ref's tree holds, as paths from the repository
// root. The pathspecs narrow the listing; with none, it is the whole tree.
func treePaths(repo, ref string, pathspecs ...string) ([]string, error) {
	args := []string{"ls-tree", "-r", "-z", "--name-only", "--full-tree", ref}
	if len(pathspecs) > 0 {
		args = append(args, "--")
		args = append(args, pathspecs...)
	}
	out, err := git(repo, args...)
	if err != nil {
		return nil, err
	}
	// ls-tree -z terminates each path with a NUL, so the split leaves a
	// trailing empty field that is not a path.
	paths := strings.Split(string(out), "\x00")
	if n := len(paths); n > 0 && paths[n-1] == "" {
		paths = paths[:n-1]
	}
	return paths, nil
}

// readBlob reads one blob out of ref's tree. A path the tree does not hold
// yields ErrNotInTree, which lets a caller tell an absent file -- a
// repository with no config, a task with no criteria -- from a git failure.
func readBlob(repo, ref, path string) ([]byte, error) {
	found, err := treePaths(repo, ref, path)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("reading %s at %s: %w", path, ref, ErrNotInTree)
	}
	return catBlob(repo, ref, path)
}

// catBlob reads a blob whose presence in the tree the caller already knows,
// which is the common case: a load lists the tree once and then reads the
// paths the listing gave it.
func catBlob(repo, ref, path string) ([]byte, error) {
	return git(repo, "cat-file", "blob", ref+":"+path)
}

// git runs one git command in repo and returns its standard output. The
// environment is stripped of the caller's git configuration so that a load
// reads the same tree whoever runs it: a global hook, a template directory or
// a pager configured on the host must not change what a definition says.
//
// The context is built here because LoadConfig and LoadDefs take none: their
// signatures are this task's contract with the tasks that consume them. This
// is the one place a caller's context would be threaded to, and a
// context-taking form of those two is the whole of that change.
func git(repo string, args ...string) ([]byte, error) {
	//nolint:gosec // the program is a literal and every argument is passed as
	// its own argv element, so nothing here reaches a shell.
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", repo}, args...)...)
	cmd.Env = append(cmd.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s in %s: %w: %s",
			strings.Join(args, " "), repo, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}
