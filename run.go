package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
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
	if dirty, err := dirtySubmodules(r.root); err == nil && len(dirty) > 0 {
		a.say("submodules with uncommitted changes run in their committed state: %s", strings.Join(dirty, ", "))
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
	// Without a terminal the command gets a connection of its own: spot-exec
	// ends it when that connection's SSH server process goes away, which a
	// shared connection would outlive.
	flags := []string{"-o", "ControlMaster=no", "-o", "ControlPath=none"}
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
	dir, err := os.MkdirTemp("", "spot-index-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	// A copy of the index, so the real one is untouched; a repository without
	// commits may have none, and git creates it.
	tmp := filepath.Join(dir, "index")
	if data, err := os.ReadFile(index); err == nil {
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return "", err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	env := append(os.Environ(), "GIT_INDEX_FILE="+tmp)
	// spot run must not execute repository code on the Mac: no hooks, no
	// fsmonitor helper, and no clean filters (which the VM does not need, as it
	// gets the files as they are).
	gitArgs := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}
	if out, err := gitOut(root, "config", "--name-only", "--get-regexp", `^filter\..*\.(clean|process)$`); err == nil {
		for line := range strings.Lines(out) {
			name := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(line), ".clean"), ".process")
			gitArgs = append(gitArgs, "-c", name+".clean=", "-c", name+".process=", "-c", name+".required=false")
		}
	}
	add := exec.Command("git", append(gitArgs, "add", "-A")...)
	add.Dir, add.Env = root, env
	if out, err := add.CombinedOutput(); err != nil {
		return "", fmt.Errorf("git add: %w: %s", err, out)
	}
	writeTree := exec.Command("git", append(gitArgs, "write-tree")...)
	writeTree.Dir, writeTree.Env = root, env
	tree, err := writeTree.Output()
	if err != nil {
		return "", fmt.Errorf("git write-tree: %w", err)
	}
	commitArgs := []string{"commit-tree", strings.TrimSpace(string(tree)), "-m", "spot run snapshot"}
	if _, err := gitOut(root, "rev-parse", "-q", "--verify", "HEAD"); err == nil {
		commitArgs = append(commitArgs, "-p", "HEAD")
	}
	return gitOut(root, commitArgs...)
}

// dirtySubmodules lists submodules with uncommitted changes: a snapshot
// records only their commit, so spot run uses their committed state.
func dirtySubmodules(root string) ([]string, error) {
	out, err := gitOut(root, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "status", "--porcelain=v2", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	var dirty []string
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		// "1 XY Sxmu ... path": m and u mark tracked and untracked changes.
		if len(f) >= 9 && f[0] == "1" && len(f[2]) == 4 && f[2][0] == 'S' && (f[2][2] == 'M' || f[2][3] == 'U') {
			dirty = append(dirty, f[len(f)-1])
		}
	}
	return dirty, nil
}
