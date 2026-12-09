package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCutDedicated(t *testing.T) {
	args, ok := cutDedicated([]string{"claude", "--dedicated", "bench"})
	assert.Equal(t, []string{"claude", "bench"}, args)
	assert.Equal(t, true, ok)

	// After "--" it belongs to the harness.
	args, ok = cutDedicated([]string{"claude", "bench", "--", "--dedicated"})
	assert.Equal(t, []string{"claude", "bench", "--", "--dedicated"}, args)
	assert.Equal(t, false, ok)
}

func TestDedicatedRecords(t *testing.T) {
	a := &App{cfg: Config{Name: "spot"}, dir: t.TempDir()}
	r := repo{name: "wunder"}
	a.markDedicated(r, "bench", true)
	assert.Equal(t, true, a.isDedicated(r, "bench"))
	assert.Equal(t, []string{"bench"}, a.dedicatedSessions(r))
	a.markDedicated(r, "bench", false)
	assert.Equal(t, false, a.isDedicated(r, "bench"))

	a.useDedicated()
	a.useDedicated()
	assert.Equal(t, "spot-dedicated", a.cfg.Name)
	assert.Equal(t, filepath.Join(a.dir, "ssh_config-dedicated"), a.sshConfig)
}

func TestSessionEnv(t *testing.T) {
	a := &App{cfg: Config{Name: "spot"}}
	r := repo{name: "wunder"}
	assert.Equal(t, "env SPOT_REPO=wunder SPOT_SESSION=fix SPOT_BRANCH=spot/fix SPOT_HARNESS=claude SPOT_VM=spot "+
		"SPOT_WORKTREE=/data/work/wunder/fix SPOT_UPLOADS=/data/work/wunder/.spot/uploads/fix "+
		"SPOT_OUTBOX=/data/work/wunder/.spot/outbox/fix "+
		"SPOT_CONVERSATION_ID=0b0c9d3e-1111-4222-8333-444455556666",
		a.sessionEnv(r, "fix", session{Harness: "claude", ID: "0b0c9d3e-1111-4222-8333-444455556666"}))
}

func TestLineLog(t *testing.T) {
	dir := t.TempDir()
	setupLog(dir, []string{"claude"})
	t.Cleanup(func() { setupLog(t.TempDir(), nil) })
	w := logLines("ssh attach", "session", "fix")
	_, err := w.Write([]byte("first\nsec"))
	require.NoError(t, err)
	_, err = w.Write([]byte("ond\n\n"))
	require.NoError(t, err)
	out, err := os.ReadFile(filepath.Join(dir, "log", "spot.log"))
	require.NoError(t, err)
	got := regexp.MustCompile(`time=\S+ (.*) pid=\d+`).ReplaceAllString(string(out), "$1")
	assert.Equal(t, `level=WARN msg="ssh attach" cmd=claude session=fix line=first
level=WARN msg="ssh attach" cmd=claude session=fix line=second
`, got)
}
