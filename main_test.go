package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShellQuote(t *testing.T) {
	got := shellJoin([]string{"go", "test", "./...", "it's", "a b", "", "$HOME"})
	assert.Equal(t, `go test ./... 'it'\''s' 'a b' '' '$HOME'`, got)
}

func TestSessionCommand(t *testing.T) {
	claude := session{Harness: "claude", ID: "1234", Args: []string{"--model", "opus 5"}}
	assert.Equal(t, `claude --session-id 1234 --model 'opus 5'`, claude.command(false))
	// Falls back to a new conversation only when --resume itself failed, not
	// when a signal (VM shutdown) killed it; the exit status is kept.
	assert.Equal(t, `claude --resume 1234 --model 'opus 5'; rc=$?; if [ $rc -gt 0 ] && [ $rc -lt 128 ]; then claude --session-id 1234 --model 'opus 5'; rc=$?; fi; (exit $rc)`, claude.command(true))

	codex := session{Harness: "codex"}
	assert.Equal(t, `codex`, codex.command(false))
	assert.Equal(t, `codex resume --last`, codex.command(true))

	agy := session{Harness: "agy", Args: []string{"-p", "x"}}
	assert.Equal(t, `agy -p x`, agy.command(false))
	assert.Equal(t, `agy --continue`, agy.command(true))
}

func TestTmuxName(t *testing.T) {
	assert.Equal(t, "wunder-fix_login_1", repo{name: "wunder"}.tmuxName("fix.login:1"))
}

// TestSnapshot checks that the snapshot commit holds staged, unstaged and
// untracked changes, leaves ignored files out, and leaves the index alone.
func TestSnapshot(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	}
	git("init", "-q")
	write(".gitignore", "ignored\n")
	write("a", "1")
	git("add", ".")
	git("commit", "-qm", "init")
	write("a", "2")
	write("b", "new")
	write("ignored", "x")
	git("add", "a")
	staged := git("diff", "--cached", "--name-only")

	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@t")
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@t")
	commit, err := snapshot(dir)
	require.NoError(t, err)

	assert.Equal(t, ".gitignore\na\nb", git("ls-tree", "--name-only", commit))
	assert.Equal(t, "2", git("show", commit+":a"))
	assert.Equal(t, git("rev-parse", "HEAD"), git("rev-parse", commit+"^"))
	assert.Equal(t, staged, git("diff", "--cached", "--name-only"))
	assert.Equal(t, "?? b", git("status", "--porcelain", "--untracked-files=all", "b"))
}
