package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"golang.org/x/term"
)

// run executes a command on the VM against the current working tree,
// including uncommitted and untracked files, and returns its exit code.
// Each local checkout keeps its own worktree on the VM, so dependencies
// and build outputs stay warm between runs.
func (a *App) run(ctx context.Context, args []string) (int, error) {
	r, err := currentRepo()
	if err != nil {
		return 1, err
	}
	// Git's own prefix: a symlinked working directory would make filepath.Rel
	// climb out of the worktree.
	rel, err := gitOut("", "rev-parse", "--show-prefix")
	if err != nil {
		return 1, err
	}
	commit, err := snapshot(r.root)
	if err != nil {
		return 1, fmt.Errorf("snapshot working tree: %w", err)
	}
	if err := a.ensureUp(ctx); err != nil {
		return 1, err
	}
	if err := a.ensureMirror(r); err != nil {
		return 1, err
	}
	sum := sha256.Sum256([]byte(r.root))
	key := hex.EncodeToString(sum[:4])
	if err := a.gitToVM(r.root, "push", "-q", "--no-verify", "--force", a.mirrorURL(r), commit+":refs/spot/run/"+key); err != nil {
		return 1, fmt.Errorf("push working tree to the VM: %w", err)
	}
	// The include files wait in RAM until spot-run unpacks them into the
	// worktree slot it claims.
	inc := "/run/spot/inc-" + newUUID()[:8] + ".tar"
	copied, err := a.copyIncludes(r, "umask 077; cat > "+inc)
	if err != nil {
		return 1, err
	}
	if !copied {
		inc = ""
	}
	var flags []string
	if term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		flags = []string{"-t"}
	}
	cmd := a.ssh(flags, shellJoin(append([]string{"spot-run", r.mirror(), r.work("run-" + key), commit, inc, rel}, args...)))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), nil
	}
	return 0, err
}

// snapshot returns a commit of the working tree on top of HEAD, built in a
// copy of the index so the user's staging area stays untouched.
func snapshot(root string) (string, error) {
	index, err := gitOut(root, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp("", "spot-index-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if src, err := os.Open(index); err == nil {
		_, err = io.Copy(tmp, src)
		_ = src.Close()
		if err != nil {
			return "", err
		}
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	env := append(os.Environ(), "GIT_INDEX_FILE="+tmp.Name())
	// No hooks or fsmonitor helpers: spot run must not execute repository code on the Mac.
	add := exec.Command("git", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "add", "-A")
	add.Dir, add.Env = root, env
	if out, err := add.CombinedOutput(); err != nil {
		return "", fmt.Errorf("git add: %w: %s", err, out)
	}
	writeTree := exec.Command("git", "write-tree")
	writeTree.Dir, writeTree.Env = root, env
	tree, err := writeTree.Output()
	if err != nil {
		return "", fmt.Errorf("git write-tree: %w", err)
	}
	return gitOut(root, "commit-tree", strings.TrimSpace(string(tree)), "-p", "HEAD", "-m", "spot run snapshot")
}
