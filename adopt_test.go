package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProjectDirName(t *testing.T) {
	assert.Equal(t, "-data-work-my-repo-ab12cd-0102-150405", projectDirName("/data/work/my_repo-ab12cd/0102-150405"))
}

func TestRewritePaths(t *testing.T) {
	in := `{"cwd":"/Users/me/repo","x":"see /Users/me/repo/a.go and /Users/me/repo2/b.go","y":"/Users/me/.claude/projects/-Users-me-repo/id/tool-results/1.txt"}` + "\n" +
		`{"cwd":"/Users/me/repo/sub"}` + "\n"
	moves := [][2]string{
		{"/Users/me/.claude/projects/-Users-me-repo", "/home/spot/.claude/projects/-data-work-r-s"},
		{"/Users/me/repo", "/data/work/r/s"},
	}
	want := `{"cwd":"/data/work/r/s","x":"see /data/work/r/s/a.go and /Users/me/repo2/b.go","y":"/home/spot/.claude/projects/-data-work-r-s/id/tool-results/1.txt"}` + "\n" +
		`{"cwd":"/data/work/r/s/sub"}` + "\n"
	assert.Equal(t, want, string(rewritePaths([]byte(in), moves)))
	// Paths are matched as they are escaped in JSON.
	assert.Equal(t, `"/data/w"`, string(rewritePaths([]byte(`"/a \"b\""`), [][2]string{{`/a "b"`, "/data/w"}})))
}

// writeFile writes data to path, creating its folders, with the given age.
func writeFile(t *testing.T, path, data string, age time.Duration) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(data), 0o600))
	mt := time.Now().Add(-age)
	require.NoError(t, os.Chtimes(path, mt, mt))
	return path
}

func TestClaudeConversations(t *testing.T) {
	claude := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	old := writeFile(t, filepath.Join(claude, "projects", "-x-repo", "11111111-1111-4111-8111-111111111111.jsonl"), "{}\n", time.Hour)
	sub := writeFile(t, filepath.Join(claude, "projects", "-x-repo-sub", "22222222-2222-4222-8222-222222222222.jsonl"), "{}\n", time.Minute)
	writeFile(t, filepath.Join(claude, "projects", "-x-other", "33333333-3333-4333-8333-333333333333.jsonl"), "{}\n", 0)

	c, ok, err := claudeFind("11111111-1111-4111-8111-111111111111")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, old, c.path)
	_, ok, err = claudeFind("44444444-4444-4444-8444-444444444444")
	require.NoError(t, err)
	assert.False(t, ok)

	c, ok, err = claudeLatest([]string{"/x/repo/sub", "/x/repo"})
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "22222222-2222-4222-8222-222222222222", c.id)
	assert.Equal(t, sub, c.path)
	_, ok, err = claudeLatest([]string{"/x/none"})
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestClaudeOpenBy(t *testing.T) {
	claude := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	dead := exec.Command("true")
	require.NoError(t, dead.Run())
	for pid, id := range map[int]string{os.Getpid(): "live", dead.Process.Pid: "dead"} {
		writeFile(t, filepath.Join(claude, "sessions", fmt.Sprint(pid)+".json"), fmt.Sprintf(`{"pid":%d,"sessionId":%q}`, pid, id), 0)
	}
	assert.Equal(t, os.Getpid(), claudeOpenBy(conversation{id: "live"}, ""))
	assert.Equal(t, 0, claudeOpenBy(conversation{id: "dead"}, ""))
	assert.Equal(t, 0, claudeOpenBy(conversation{id: "other"}, ""))
}

func TestCodexConversations(t *testing.T) {
	codex := t.TempDir()
	t.Setenv("CODEX_HOME", codex)
	rollout := func(day, id, cwd string, age time.Duration) string {
		meta := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q}}`+"\n"+`{"type":"turn"}`+"\n", id, cwd)
		return writeFile(t, filepath.Join(codex, "sessions", "2026", "12", day, "rollout-2026-12-"+day+"T10-00-00-"+id+".jsonl"), meta, age)
	}
	old := rollout("01", "01a00000-0000-7000-8000-000000000001", "/x/repo", time.Hour)
	rollout("02", "01a00000-0000-7000-8000-000000000002", "/x/other", 0)
	writeFile(t, filepath.Join(codex, "sessions", "2026", "12", "03", "rollout-broken.jsonl"), "not json\n", 0)

	c, ok, err := codexFind("01a00000-0000-7000-8000-000000000001")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, conversation{harness: "codex", id: "01a00000-0000-7000-8000-000000000001", path: old, dir: "/x/repo", updated: c.updated}, c)

	c, ok, err = codexLatest([]string{"/x/repo/sub", "/x/repo"})
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "01a00000-0000-7000-8000-000000000001", c.id)
	_, ok, err = codexLatest([]string{"/x/none"})
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestPickConversation(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("PATH", "/nonexistent") // no opencode
	writeFile(t, filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", "-x-repo", "11111111-1111-4111-8111-111111111111.jsonl"), "{}\n", time.Hour)
	writeFile(t, filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "2026", "12", "01", "rollout-x-01a00000-0000-7000-8000-000000000001.jsonl"),
		`{"type":"session_meta","payload":{"id":"01a00000-0000-7000-8000-000000000001","cwd":"/x/repo"}}`+"\n", time.Minute)

	// The most recently used of every harness, or of the one named.
	c, err := pickConversation("", "", []string{"/x/repo"})
	require.NoError(t, err)
	assert.Equal(t, "codex", c.harness)
	c, err = pickConversation("claude", "", []string{"/x/repo"})
	require.NoError(t, err)
	assert.Equal(t, "11111111-1111-4111-8111-111111111111", c.id)
	c, err = pickConversation("", "11111111-1111-4111-8111-111111111111", nil)
	require.NoError(t, err)
	assert.Equal(t, "claude", c.harness)

	_, err = pickConversation("", "44444444-4444-4444-8444-444444444444", nil)
	assert.EqualError(t, err, "no conversation 44444444-4444-4444-8444-444444444444 on this Mac")
	_, err = pickConversation("", "", []string{"/x/none", "/x"})
	assert.EqualError(t, err, "no conversation started in /x/none; name one: spot adopt [harness] <conversation-id>")
}

func TestCwdUnder(t *testing.T) {
	lsof := "p10\nfcwd\nn/x/repo2\np11\nfcwd\nn/x/repo/sub\n"
	assert.Equal(t, 11, cwdUnder(lsof, "/x/repo"))
	assert.Equal(t, 10, cwdUnder(lsof, "/x/repo2"))
	assert.Equal(t, 0, cwdUnder(lsof, "/y"))
}

// TestRestoreSnapshot runs the VM's restore script against a mirror: the
// worktree at HEAD gets the snapshot's changes, unstaged, and the ref goes.
func TestRestoreSnapshot(t *testing.T) {
	// snapshot runs git commit-tree, which needs an identity; CI has none.
	for _, kv := range [][2]string{{"GIT_AUTHOR_NAME", "t"}, {"GIT_AUTHOR_EMAIL", "t@t"}, {"GIT_COMMITTER_NAME", "t"}, {"GIT_COMMITTER_EMAIL", "t@t"}} {
		t.Setenv(kv[0], kv[1])
	}
	dir := t.TempDir()
	local, mirror, work := filepath.Join(dir, "local"), filepath.Join(dir, "mirror.git"), filepath.Join(dir, "work")
	run := func(cwd string, args ...string) string {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = cwd
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return string(out)
	}
	require.NoError(t, os.MkdirAll(local, 0o700))
	run(local, "git", "init", "-q")
	require.NoError(t, os.WriteFile(filepath.Join(local, "a"), []byte("a\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(local, "b"), []byte("b\n"), 0o600))
	run(local, "git", "add", ".")
	run(local, "git", "commit", "-qm", "init")
	require.NoError(t, os.WriteFile(filepath.Join(local, "a"), []byte("a2\n"), 0o600))
	require.NoError(t, os.Remove(filepath.Join(local, "b")))
	require.NoError(t, os.WriteFile(filepath.Join(local, "c"), []byte("c\n"), 0o600))
	run(local, "git", "add", "c")
	snap, err := snapshot(local)
	require.NoError(t, err)

	run(dir, "git", "init", "-q", "--bare", mirror)
	run(local, "git", "push", "-q", mirror, "HEAD:refs/heads/spot/s", snap+":"+adoptRef("s"))
	run(dir, "git", "-C", mirror, "worktree", "add", "-q", work, "spot/s")
	run(dir, "bash", "-ec", restoreSnapshot(mirror, work, adoptRef("s")))

	assert.Equal(t, " M a\n D b\n?? c\n", run(work, "git", "status", "--porcelain"))
	assert.Equal(t, "", run(dir, "git", "-C", mirror, "for-each-ref", "refs/spot"))
}
