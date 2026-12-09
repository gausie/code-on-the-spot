package main

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigArchive(t *testing.T) {
	home := t.TempDir()
	write := func(rel, data string) {
		p := filepath.Join(home, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(data), 0o600))
	}
	write(".claude/skills/a/SKILL.md", "skill a")
	write(".claude/skills/a/.env", "SECRET=1")
	write(".claude/skills/a/.git/config", "git")
	write(".claude/skills/a/api-token.txt", "t")
	write(".agents/skills/b/SKILL.md", "skill b")
	write(".claude/CLAUDE.md", "be brief\n")
	write(".gemini/GEMINI.md", "")
	write(".codex/auth.json", `{"token":"x"}`)
	write(".claude/settings.json", `{"model":"opus","env":{"KEY":"x"},"hooks":{},"apiKeyHelper":"x","effortLevel":"high"}`)
	// Links: into home followed, out of home skipped.
	require.NoError(t, os.Symlink(filepath.Join(home, ".agents/skills/b"), filepath.Join(home, ".claude/skills/b")))
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "SKILL.md"), []byte("x"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(home, ".claude/skills/c")))

	data, copied, err := configArchive(home)
	require.NoError(t, err)
	files := map[string]string{}
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		b, err := io.ReadAll(tr)
		require.NoError(t, err)
		files[h.Name] = string(b)
	}
	assert.Equal(t, map[string]string{
		".claude/skills/a/SKILL.md":           "skill a",
		".claude/skills/b/SKILL.md":           "skill b",
		".agents/skills/b/SKILL.md":           "skill b",
		".spot/user-guides/.claude/CLAUDE.md": "be brief\n",
		".spot/mac-claude-settings.json":      "{\n  \"effortLevel\": \"high\",\n  \"model\": \"opus\"\n}",
	}, files)
	assert.Equal(t, []string{
		"~/.claude/skills (2 files)", "~/.agents/skills (1 files)", "~/.claude/CLAUDE.md",
		"~/.claude/settings.json (without env, apiKeyHelper, awsAuthRefresh, awsCredentialExport, otelHeadersHelper, hooks, statusLine, enabledPlugins, extraKnownMarketplaces, remoteControlAtStartup)",
	}, copied)
}
