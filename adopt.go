package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// conversation is a harness's conversation on the Mac.
type conversation struct {
	harness string
	id      string
	path    string // its transcript; empty for opencode, which keeps a database
	dir     string // the directory it was started in
	updated time.Time
}

// conversationStore is where a harness keeps its conversations on the Mac
// (see conversations.go).
type conversationStore struct {
	// find returns the conversation with the ID; ok is false when the
	// harness has none.
	find func(id string) (c conversation, ok bool, err error)
	// latest returns the most recently used conversation started in one of
	// dirs, the checkout's top level among them.
	latest func(dirs []string) (c conversation, ok bool, err error)
	// openBy returns the pid of a process on the Mac that has the
	// conversation open, or 0.
	openBy func(c conversation, root string) int
	// upload copies the conversation to the VM, where the harness resumes it
	// by its ID in the session's worktree.
	upload func(a *App, r repo, name string, c conversation) error
}

// adoptable lists, in search order, the harnesses whose conversations can
// move. agy keeps its workspace path inside protobuf blobs in its database,
// which cannot be rewritten safely: a moved conversation would keep working
// in the Mac's directory.
var adoptable = []string{"claude", "codex", "opencode"}

// adoption moves a conversation from the Mac into a new session, together
// with the working tree it ran in.
type adoption struct {
	snapshot string // commit of the working tree on top of HEAD
	conv     conversation
}

// adoptRef holds the snapshot on the VM until the worktree has it.
func adoptRef(name string) string { return "refs/spot/adopt/" + name }

// restoreSnapshot puts the snapshot's files into the worktree, which is at
// HEAD: changes show as unstaged, new files as untracked, as they were on
// the Mac (minus the staging).
func restoreSnapshot(mirror, worktree, ref string) string {
	return fmt.Sprintf("git -C %[2]s restore --source=%[3]s --worktree -- :/\ngit -C %[1]s update-ref -d %[3]s",
		shellQuote(mirror), shellQuote(worktree), shellQuote(ref))
}

// adopt starts a session that continues a conversation from the Mac: the
// worktree gets the checkout's HEAD and uncommitted changes, and the
// harness on the VM resumes the conversation. harness and id may be empty:
// without an ID it takes the most recently used conversation started in the
// current directory or the checkout's top level.
func (a *App) adopt(ctx context.Context, harness, id, name string, args []string) error {
	switch {
	case harness == "agy":
		return fmt.Errorf("agy conversations cannot move to the VM: agy keeps the Mac's directory inside its conversation database")
	case harness != "" && !slices.Contains(adoptable, harness):
		return fmt.Errorf("%s has no conversation to move; spot adopt takes %s", harness, strings.Join(adoptable, ", "))
	}
	r, err := currentRepo()
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	c, err := pickConversation(harness, id, []string{cwd, r.root})
	if err != nil {
		return err
	}
	if !validID.MatchString(c.id) {
		return fmt.Errorf("%s conversation %q has an unexpected ID", c.harness, c.id)
	}
	if err := a.waitForExit(ctx, c, r.root); err != nil {
		return err
	}
	snap, err := snapshot(r.root)
	if err != nil {
		return fmt.Errorf("snapshot working tree: %w", err)
	}
	if dirty, err := dirtySubmodules(r.root); err == nil && len(dirty) > 0 {
		a.say("submodules with uncommitted changes move in their committed state: %s", strings.Join(dirty, ", "))
	}
	if name == "" {
		name = time.Now().Format("0102-150405")
	}
	if a.dedicated != "" {
		if err := a.checkDedicatedName(r, name); err != nil {
			return err
		}
	}
	if err := a.ensureUp(ctx); err != nil {
		return err
	}
	a.say("adopting %s conversation %s", c.harness, c.id)
	return a.createSession(ctx, r, name, session{Harness: c.harness, ID: c.id, Args: args}, &adoption{snapshot: snap, conv: c})
}

// pickConversation finds the conversation by ID, or the most recently used
// one in dirs, among the harness's conversations or every adoptable
// harness's.
func pickConversation(harness, id string, dirs []string) (conversation, error) {
	names := adoptable
	if harness != "" {
		names = []string{harness}
	}
	var best conversation
	found := false
	for _, h := range names {
		store := conversationStores[h]
		var c conversation
		var ok bool
		var err error
		if id != "" {
			c, ok, err = store.find(id)
		} else {
			c, ok, err = store.latest(dirs)
		}
		if err != nil {
			return conversation{}, fmt.Errorf("%s conversations: %w", h, err)
		}
		if ok && id != "" {
			return c, nil
		}
		if ok && (!found || c.updated.After(best.updated)) {
			best, found = c, true
		}
	}
	switch {
	case found:
		return best, nil
	case id != "":
		return conversation{}, fmt.Errorf("no conversation %s on this Mac", id)
	}
	return conversation{}, fmt.Errorf("no conversation started in %s; name one: spot adopt [harness] <conversation-id>", dirs[0])
}

// waitForExit waits until no harness on the Mac has the conversation open:
// it would keep working on a conversation that has moved.
func (a *App) waitForExit(ctx context.Context, c conversation, root string) error {
	openBy := conversationStores[c.harness].openBy
	pid := openBy(c, root)
	if pid == 0 {
		return nil
	}
	a.say("%s (pid %d) has conversation %s open; waiting for it to quit (Ctrl-C to stop)", c.harness, pid, c.id)
	for openBy(c, root) != 0 {
		if err := sleepCtx(ctx, 500*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

// tarFile is a file for uploadFiles, with its path in the archive.
type tarFile struct {
	name string
	data []byte
}

// uploadFiles unpacks the files into dir on the VM, a shell word that may
// start with ~/.
func (a *App) uploadFiles(dir string, files []tarFile) error {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o600, Size: int64(len(f.data)), ModTime: time.Now()}); err != nil {
			return err
		}
		if _, err := tw.Write(f.data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	ssh := a.ssh(nil, fmt.Sprintf("mkdir -p %[1]s && tar -x -C %[1]s", dir))
	ssh.Stdin, ssh.Stderr = &buf, os.Stderr
	return ssh.Run()
}

// rewritePaths replaces each move's from path, and paths under it, with its
// to path in JSON text.
func rewritePaths(data []byte, moves [][2]string) []byte {
	for _, m := range moves {
		// A path ends where a character that cannot continue a file name
		// follows: /x/repo moves, /x/repo2 does not.
		re := regexp.MustCompile(regexp.QuoteMeta(jsonInner(m[0])) + `([^A-Za-z0-9._-]|$)`)
		data = re.ReplaceAll(data, []byte(strings.ReplaceAll(jsonInner(m[1]), "$", "$$")+"${1}"))
	}
	return data
}

// jsonInner is s as it appears inside a JSON string.
func jsonInner(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(strings.TrimSpace(b.String()), `"`)[1:]
}

// openers returns the pids of the processes that have path open.
func openers(path string) []int {
	out, _ := exec.Command("lsof", "-t", "--", path).Output()
	var pids []int
	for f := range strings.FieldsSeq(string(out)) {
		if pid, err := strconv.Atoi(f); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}
