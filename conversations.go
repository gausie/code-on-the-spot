package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Where Claude Code, Codex and opencode keep their conversations on the Mac
// and on the VM, for spot adopt. None of this is a documented interface: it
// is what the harnesses do today.
var conversationStores = map[string]conversationStore{
	"claude":   {find: claudeFind, latest: claudeLatest, openBy: claudeOpenBy, upload: claudeUpload},
	"codex":    {find: codexFind, latest: codexLatest, openBy: codexOpenBy, upload: codexUpload},
	"opencode": {find: opencodeFind, latest: opencodeLatest, openBy: opencodeOpenBy, upload: opencodeUpload},
}

func homeDir(env, rel string) string {
	if d := os.Getenv(env); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, rel)
}

// Claude Code keeps each conversation in
// ~/.claude/projects/<directory>/<id>.jsonl, with subagent transcripts and
// saved tool output in a folder <id>/ next to it.

func claudeDir() string { return homeDir("CLAUDE_CONFIG_DIR", ".claude") }

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// projectDirName is the folder under projects/ where Claude Code keeps the
// conversations started in dir.
func projectDirName(dir string) string { return nonAlnum.ReplaceAllString(dir, "-") }

func claudeConversation(path string) (conversation, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return conversation{}, false, err
	}
	return conversation{harness: "claude", id: strings.TrimSuffix(filepath.Base(path), ".jsonl"), path: path, updated: info.ModTime()}, true, nil
}

func claudeFind(id string) (conversation, bool, error) {
	matches, _ := filepath.Glob(filepath.Join(claudeDir(), "projects", "*", id+".jsonl"))
	if len(matches) == 0 {
		return conversation{}, false, nil
	}
	return claudeConversation(matches[0])
}

func claudeLatest(dirs []string) (conversation, bool, error) {
	var all []string
	for _, d := range dirs {
		matches, _ := filepath.Glob(filepath.Join(claudeDir(), "projects", projectDirName(d), "*.jsonl"))
		all = append(all, matches...)
	}
	path := newest(all)
	if path == "" {
		return conversation{}, false, nil
	}
	return claudeConversation(path)
}

// claudeOpenBy reads the files a running Claude Code keeps in sessions/.
func claudeOpenBy(c conversation, _ string) int {
	files, _ := filepath.Glob(filepath.Join(claudeDir(), "sessions", "*.json"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var s struct {
			PID       int    `json:"pid"`
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(data, &s) != nil || s.SessionID != c.id || s.PID <= 0 {
			continue
		}
		// A file left by a Claude Code that died names a pid nobody has.
		if err := syscall.Kill(s.PID, 0); err == nil || errors.Is(err, syscall.EPERM) {
			return s.PID
		}
	}
	return 0
}

// claudeUpload copies the transcript and its folder into the VM's projects
// folder for the worktree, where claude --resume looks. Mac paths in the
// transcripts move with it: the checkout to the worktree and the
// transcript's folder to the VM's.
func claudeUpload(a *App, r repo, name string, c conversation) error {
	home, err := a.remote(`printf %s "$HOME"`)
	if err != nil {
		return fmt.Errorf("home folder on the VM: %w", err)
	}
	localDir := filepath.Dir(c.path)
	vmDir := home + "/.claude/projects/" + projectDirName(r.work(name))
	moves := [][2]string{{localDir, vmDir}, {r.root, r.work(name)}}
	var files []tarFile
	err = walkFiles(localDir, []string{c.path, filepath.Join(localDir, c.id)}, func(rel string, data []byte) {
		if strings.HasSuffix(rel, ".jsonl") {
			data = rewritePaths(data, moves)
		}
		files = append(files, tarFile{rel, data})
	})
	if err != nil {
		return fmt.Errorf("read conversation %s: %w", c.id, err)
	}
	if err := a.uploadFiles(shellQuote(vmDir), files); err != nil {
		return fmt.Errorf("copy conversation %s to the VM: %w", c.id, err)
	}
	return nil
}

// Codex keeps each conversation in
// ~/.codex/sessions/YYYY/MM/DD/rollout-<time>-<id>.jsonl, whose first line
// names its directory. Its databases are indexes that it rebuilds from the
// rollouts.

func codexDir() string { return homeDir("CODEX_HOME", ".codex") }

func codexRollouts() []string {
	matches, _ := filepath.Glob(filepath.Join(codexDir(), "sessions", "*", "*", "*", "rollout-*.jsonl"))
	return matches
}

// codexConversation reads the rollout's first line, its session_meta.
func codexConversation(path string) (conversation, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return conversation{}, false, err
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return conversation{}, false, nil
	}
	var meta struct {
		Type    string `json:"type"`
		Payload struct {
			ID  string `json:"id"`
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &meta) != nil || meta.Type != "session_meta" {
		return conversation{}, false, nil
	}
	info, err := f.Stat()
	if err != nil {
		return conversation{}, false, err
	}
	return conversation{harness: "codex", id: meta.Payload.ID, path: path, dir: meta.Payload.Cwd, updated: info.ModTime()}, true, nil
}

func codexFind(id string) (conversation, bool, error) {
	for _, p := range codexRollouts() {
		if strings.HasSuffix(p, "-"+id+".jsonl") {
			return codexConversation(p)
		}
	}
	return conversation{}, false, nil
}

func codexLatest(dirs []string) (conversation, bool, error) {
	paths := codexRollouts()
	modTimes := map[string]time.Time{}
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil {
			modTimes[p] = info.ModTime()
		}
	}
	slices.SortFunc(paths, func(x, y string) int { return modTimes[y].Compare(modTimes[x]) })
	for _, p := range paths {
		c, ok, err := codexConversation(p)
		if err == nil && ok && slices.Contains(dirs, c.dir) {
			return c, true, nil
		}
	}
	return conversation{}, false, nil
}

// codexOpenBy: a running Codex keeps its rollout open.
func codexOpenBy(c conversation, _ string) int {
	if pids := openers(c.path); len(pids) > 0 {
		return pids[0]
	}
	return 0
}

// codexUpload puts the rollout at the same place under the VM's
// ~/.codex/sessions, with the checkout's paths moved to the worktree.
func codexUpload(a *App, r repo, name string, c conversation) error {
	sessions := filepath.Join(codexDir(), "sessions")
	rel, err := filepath.Rel(sessions, c.path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(c.path)
	if err != nil {
		return fmt.Errorf("read conversation %s: %w", c.id, err)
	}
	data = rewritePaths(data, [][2]string{{r.root, r.work(name)}})
	if err := a.uploadFiles("~/.codex/sessions", []tarFile{{filepath.ToSlash(rel), data}}); err != nil {
		return fmt.Errorf("copy conversation %s to the VM: %w", c.id, err)
	}
	return nil
}

// opencode keeps its sessions in a database behind a server; its CLI lists,
// exports and imports them. --standalone keeps spot from starting the
// background service.

func opencodeCLI(dir string, args ...string) ([]byte, error) {
	if _, err := exec.LookPath("opencode"); err != nil {
		return nil, errNoOpencode
	}
	cmd := exec.Command("opencode", append(args, "--standalone")...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("opencode %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

var errNoOpencode = errors.New("opencode is not installed")

// opencodeExport is a session as opencode session export writes it.
type opencodeExport struct {
	Info struct {
		ID   string `json:"id"`
		Time struct {
			Updated int64 `json:"updated"`
		} `json:"time"`
		Location struct {
			Directory string `json:"directory"`
		} `json:"location"`
	} `json:"info"`
}

func opencodeFind(id string) (conversation, bool, error) {
	if !strings.HasPrefix(id, "ses_") {
		return conversation{}, false, nil
	}
	out, err := opencodeCLI("", "session", "export", id)
	if errors.Is(err, errNoOpencode) {
		return conversation{}, false, nil
	}
	if err != nil {
		// Export fails the same way for an unknown ID as for a broken
		// opencode; either way there is no conversation to move.
		return conversation{}, false, nil
	}
	var e opencodeExport
	if err := json.Unmarshal(out, &e); err != nil {
		return conversation{}, false, fmt.Errorf("export of %s: %w", id, err)
	}
	return conversation{harness: "opencode", id: e.Info.ID, dir: e.Info.Location.Directory, updated: time.UnixMilli(e.Info.Time.Updated)}, true, nil
}

// opencodeLatest lists the sessions of the project, the repository the
// last of dirs is in.
func opencodeLatest(dirs []string) (conversation, bool, error) {
	out, err := opencodeCLI(dirs[len(dirs)-1], "session", "list", "--format", "json")
	if errors.Is(err, errNoOpencode) {
		return conversation{}, false, nil
	}
	if err != nil {
		return conversation{}, false, err
	}
	var list []struct {
		ID        string `json:"id"`
		Updated   int64  `json:"updated"`
		Directory string `json:"directory"`
	}
	// No sessions yet prints nothing.
	if len(bytes.TrimSpace(out)) > 0 {
		if err := json.Unmarshal(out, &list); err != nil {
			return conversation{}, false, fmt.Errorf("session list: %w", err)
		}
	}
	var best conversation
	found := false
	for _, s := range list {
		if slices.Contains(dirs, s.Directory) && (!found || s.Updated > best.updated.UnixMilli()) {
			best = conversation{harness: "opencode", id: s.ID, dir: s.Directory, updated: time.UnixMilli(s.Updated)}
			found = true
		}
	}
	return best, found, nil
}

// opencodeOpenBy finds an opencode running in the checkout: the database
// has no per-session lock to look at.
func opencodeOpenBy(_ conversation, root string) int {
	out, _ := exec.Command("lsof", "-a", "-c", "opencode", "-d", "cwd", "-Fpn").Output()
	return cwdUnder(string(out), root)
}

// cwdUnder reads lsof -Fpn output and returns the first process whose
// directory is root or inside it, or 0.
func cwdUnder(lsof, root string) int {
	pid := 0
	for line := range strings.Lines(lsof) {
		line = strings.TrimSuffix(line, "\n")
		switch {
		case strings.HasPrefix(line, "p"):
			_, _ = fmt.Sscan(line[1:], &pid)
		case strings.HasPrefix(line, "n") && within(line[1:], root):
			return pid
		}
	}
	return 0
}

// opencodeUpload exports the session, moves the checkout's paths to the
// worktree, and imports it with the VM's opencode.
func opencodeUpload(a *App, r repo, name string, c conversation) error {
	data, err := opencodeCLI(r.root, "session", "export", c.id)
	if err != nil {
		return fmt.Errorf("export conversation %s: %w", c.id, err)
	}
	data = rewritePaths(data, [][2]string{{r.root, r.work(name)}})
	tmp := "/tmp/spot-import-" + newUUID()[:8] + ".json"
	ssh := a.ssh(nil, "umask 077; cat > "+tmp)
	ssh.Stdin, ssh.Stderr = bytes.NewReader(data), os.Stderr
	if err := ssh.Run(); err != nil {
		return fmt.Errorf("copy conversation %s to the VM: %w", c.id, err)
	}
	script := fmt.Sprintf("cd %s && opencode session import --standalone %s >&2; rc=$?; rm -f %s; exit $rc", shellQuote(r.work(name)), tmp, tmp)
	if _, err := a.remote("bash -lc " + shellQuote(script)); err != nil {
		return fmt.Errorf("import conversation %s on the VM: %w", c.id, err)
	}
	return nil
}

// newest returns the most recently modified of paths, or "".
func newest(paths []string) string {
	var best string
	var bestTime time.Time
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && info.ModTime().After(bestTime) {
			best, bestTime = p, info.ModTime()
		}
	}
	return best
}

// walkFiles calls fn with the contents of each regular file in paths, and
// in the folders among them, named relative to base. Missing paths are
// skipped.
func walkFiles(base string, paths []string, fn func(rel string, data []byte)) error {
	for _, p := range paths {
		err := filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(base, path)
			if err != nil {
				return err
			}
			fn(filepath.ToSlash(rel), data)
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
