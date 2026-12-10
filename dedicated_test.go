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
	type cut struct {
		Args      []string
		Dedicated bool
		ID        string
		Err       string
	}
	do := func(args ...string) cut {
		rest, ok, id, err := cutDedicated(args)
		c := cut{Args: rest, Dedicated: ok, ID: id}
		if err != nil {
			c.Err = err.Error()
		}
		return c
	}
	// Starting a session: a new VM, so the next word is the session name.
	assert.Equal(t, cut{Args: []string{"claude", "bench"}, Dedicated: true}, do("claude", "--dedicated", "bench"))
	assert.Equal(t, cut{Args: []string{"adopt"}, Dedicated: true}, do("adopt", "--dedicated"))
	// Any other command names an existing VM.
	assert.Equal(t, cut{Args: []string{"ssh", "ls"}, Dedicated: true, ID: "d1a2b3"}, do("ssh", "--dedicated", "d1a2b3", "ls"))
	assert.Equal(t, cut{Args: []string{"attach", "bench"}, Dedicated: true, ID: "d1a2b3"}, do("attach", "bench", "--dedicated", "d1a2b3"))
	assert.Equal(t, cut{Err: "--dedicated needs the ID of a dedicated VM (spot ls lists them)"}, do("ssh", "--dedicated"))
	assert.Equal(t, cut{Err: "--dedicated needs the ID of a dedicated VM (spot ls lists them)"}, do("ssh", "--dedicated", "--", "ls"))
	assert.Equal(t, cut{Err: "put --dedicated after the command"}, do("--dedicated", "d1a2b3", "ssh"))
	// After "--" it belongs to the harness.
	assert.Equal(t, cut{Args: []string{"claude", "bench", "--", "--dedicated"}}, do("claude", "bench", "--", "--dedicated"))
}

func TestDedicatedRecords(t *testing.T) {
	a := &App{cfg: Config{Name: "spot"}, dir: t.TempDir()}
	r := repo{name: "wunder"}
	a.useDedicated("d1a2b3")
	a.useDedicated("000000")
	assert.Equal(t, "spot-dedicated-d1a2b3", a.cfg.Name)
	assert.Equal(t, filepath.Join(a.dir, "ssh_config-d1a2b3"), a.sshConfig)

	a.markDedicated(r, "bench", true)
	assert.Equal(t, "d1a2b3", a.dedicatedID(r, "bench"))
	assert.Equal(t, "", a.dedicatedID(r, "other"))
	assert.Equal(t, "session bench is on dedicated VM d1a2b3; spot attach bench resumes it, spot rm bench removes it",
		a.checkDedicatedName(r, "bench").Error())
	a.markDedicated(r, "bench", false)
	assert.Equal(t, "", a.dedicatedID(r, "bench"))

	// Older spot versions recorded sessions on their single dedicated VM empty.
	require.NoError(t, os.WriteFile(a.dedicatedRecord(r, "old"), nil, 0o600))
	assert.Equal(t, "dedicated", a.dedicatedID(r, "old"))
	assert.Regexp(t, `^[0-9a-f]{6}$`, newDedicatedID())
	assert.Equal(t, "spot-dedicated", dedicatedName("spot", "dedicated"))
}

func TestSessionVars(t *testing.T) {
	a := &App{cfg: Config{Name: "spot"}}
	r := repo{name: "wunder"}
	assert.Equal(t, []string{"SPOT_REPO=wunder", "SPOT_SESSION=fix", "SPOT_BRANCH=spot/fix", "SPOT_HARNESS=claude", "SPOT_VM=spot",
		"SPOT_WORKTREE=/data/work/wunder/fix", "SPOT_UPLOADS=/data/work/wunder/.spot/uploads/fix",
		"SPOT_OUTBOX=/data/work/wunder/.spot/outbox/fix",
		"SPOT_CONVERSATION_ID=0b0c9d3e-1111-4222-8333-444455556666"},
		a.sessionVars(r, "fix", session{Harness: "claude", ID: "0b0c9d3e-1111-4222-8333-444455556666"}))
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
