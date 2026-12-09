package main

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The harnesses' settings, instructions, skills, commands and agents from
// the Mac, copied to the VM by spot sync-config and when spot creates a VM.
// Credentials and API keys never move: each VM signs in with spot login.

// configPaths are copied from the Mac's home to the same place on the VM.
var configPaths = []string{
	".claude/agents", ".claude/commands", ".claude/skills", ".claude/output-styles",
	".codex/prompts", ".codex/skills", ".agents/skills",
	".gemini/commands",
	".config/opencode/agent", ".config/opencode/agents", ".config/opencode/command", ".config/opencode/commands",
}

// userGuides are the harnesses' global instructions. On the VM they go to
// ~/.spot/user-guides/, and the VM appends them to spot's own guidance in
// the same file (see the guidance in vm/startup.sh).
var userGuides = []string{".claude/CLAUDE.md", ".codex/AGENTS.md", ".gemini/GEMINI.md", ".config/opencode/AGENTS.md"}

// claudeSettings is Claude Code's settings file; it is merged into the VM's.
const claudeSettings = ".claude/settings.json"

// unsafeSettings are Claude Code settings that hold secrets or run Mac
// programs, or that would start Mac-only features on the VM.
var unsafeSettings = []string{"env", "apiKeyHelper", "awsAuthRefresh", "awsCredentialExport", "otelHeadersHelper",
	"hooks", "statusLine", "enabledPlugins", "extraKnownMarketplaces", "remoteControlAtStartup"}

// secretName matches file names that may hold credentials; they are skipped.
func secretName(name string) bool {
	n := strings.ToLower(name)
	return slices.Contains([]string{"auth.json", ".netrc", "credentials", "credentials.json", ".credentials.json"}, n) ||
		strings.HasSuffix(n, ".pem") || strings.HasSuffix(n, ".key") || strings.HasSuffix(n, ".p12") ||
		strings.Contains(n, "secret") || strings.Contains(n, "token")
}

const (
	maxConfigFile  = 20 << 20
	maxConfigTotal = 200 << 20
)

// configArchive builds the tar of what moves, rooted at the VM's home.
func configArchive(home string) ([]byte, []string, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	var copied []string
	total := 0
	add := func(name string, data []byte, mode fs.FileMode) error {
		total += len(data)
		if total > maxConfigTotal {
			return fmt.Errorf("harness config exceeds %d MB", maxConfigTotal>>20)
		}
		return writeTar(tw, name, data, mode)
	}
	for _, p := range configPaths {
		n, err := addTree(home, p, add)
		if err != nil {
			return nil, nil, err
		}
		if n > 0 {
			copied = append(copied, fmt.Sprintf("~/%s (%d files)", p, n))
		}
	}
	for _, g := range userGuides {
		data, err := os.ReadFile(filepath.Join(home, g))
		if err != nil || len(bytes.TrimSpace(data)) == 0 {
			continue
		}
		if err := add(".spot/user-guides/"+g, data, 0o600); err != nil {
			return nil, nil, err
		}
		copied = append(copied, "~/"+g)
	}
	if data, err := os.ReadFile(filepath.Join(home, claudeSettings)); err == nil {
		safe, err := safeClaudeSettings(data)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", claudeSettings, err)
		}
		if err := add(".spot/mac-claude-settings.json", safe, 0o600); err != nil {
			return nil, nil, err
		}
		copied = append(copied, "~/"+claudeSettings+" (without "+strings.Join(unsafeSettings, ", ")+")")
	}
	if err := tw.Close(); err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), copied, nil
}

func writeTar(tw *tar.Writer, name string, data []byte, mode fs.FileMode) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: int64(mode.Perm()), Size: int64(len(data))}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

// addTree adds the files under home/rel, following links that stay inside
// home and skipping hidden entries (.git, .env), secrets and large files.
func addTree(home, rel string, add func(string, []byte, fs.FileMode) error) (int, error) {
	n := 0
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return 0, err
	}
	var walk func(src, dst string) error
	walk = func(src, dst string) error {
		real, err := filepath.EvalSymlinks(src)
		if err != nil || !within(real, realHome) {
			return nil
		}
		fi, err := os.Stat(real)
		if err != nil {
			return nil
		}
		if !fi.IsDir() {
			if fi.Size() > maxConfigFile || secretName(fi.Name()) {
				return nil
			}
			data, err := os.ReadFile(real)
			if err != nil {
				return nil
			}
			n++
			return add(dst, data, fi.Mode())
		}
		entries, err := os.ReadDir(real)
		if err != nil {
			return nil
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") || e.Name() == "node_modules" {
				continue
			}
			if err := walk(filepath.Join(src, e.Name()), dst+"/"+e.Name()); err != nil {
				return err
			}
		}
		return nil
	}
	return n, walk(filepath.Join(home, rel), rel)
}

// safeClaudeSettings drops the settings that must not leave the Mac.
func safeClaudeSettings(data []byte) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	for _, k := range unsafeSettings {
		delete(m, k)
	}
	return json.MarshalIndent(m, "", "  ")
}

// installConfig unpacks the archive into the VM's home, merges Claude's
// settings into the VM's (the Mac's values win), and appends the user's
// instructions to spot's guidance.
// Links on the VM belong to its own installs (cua-driver links its skill)
// and are kept.
const installConfig = `set -e
cd ~
find .claude .codex .agents .gemini .config/opencode -type l 2>/dev/null > ~/.spot-config-links || true
tar -x -C ~ --exclude-from ~/.spot-config-links
rm -f ~/.spot-config-links
s=~/.spot/mac-claude-settings.json
if [ -f "$s" ]; then
  mkdir -p ~/.claude
  [ -s ~/.claude/settings.json ] || echo '{}' > ~/.claude/settings.json
  jq -s '.[0] * .[1]' ~/.claude/settings.json "$s" > ~/.claude/settings.json.tmp
  mv ~/.claude/settings.json.tmp ~/.claude/settings.json
  rm -f "$s"
fi
for g in ~/.claude/CLAUDE.md ~/.codex/AGENTS.md ~/.gemini/GEMINI.md ~/.config/opencode/AGENTS.md; do
  [ -f "$g" ] && head -1 "$g" | grep -q '^<!-- spot: managed -->$' || continue
  if ! grep -q '^<!-- spot: end -->$' "$g"; then echo "spot: $g gets your instructions at the VM's next start (spot restart)" >&2; continue; fi
  u=~/.spot/user-guides/${g#"$HOME"/}
  { sed '/^<!-- spot: end -->$/q' "$g"; if [ -s "$u" ]; then echo; cat "$u"; fi; } > "$g.tmp"
  mv "$g.tmp" "$g"
done`

// syncConfig copies the harnesses' safe configuration to the VM.
func (a *App) syncConfig() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	data, copied, err := configArchive(home)
	if err != nil {
		return err
	}
	ssh := a.ssh(nil, "bash -c "+shellQuote(installConfig))
	ssh.Stdin, ssh.Stderr = bytes.NewReader(data), os.Stderr
	if err := ssh.Run(); err != nil {
		return fmt.Errorf("install harness config on the VM: %w", err)
	}
	if len(copied) == 0 {
		a.say("no harness config on the Mac to copy")
		return nil
	}
	a.say("copied to the VM: %s", strings.Join(copied, ", "))
	return nil
}
