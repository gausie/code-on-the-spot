package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The dedicated VM is a second VM, <name>-dedicated with a data disk of its
// own, for work that must not share CPUs with other sessions (benchmarks).
// It holds one session at a time and stops itself when idle, like the
// shared VM. spot remembers which sessions live there, so spot attach and
// spot rm find them without --dedicated.

const dedicatedFlag = "--dedicated"

// cutDedicated removes --dedicated from args before any "--".
func cutDedicated(args []string) ([]string, bool) {
	end := len(args)
	if i := slices.Index(args, "--"); i >= 0 {
		end = i
	}
	i := slices.Index(args[:end], dedicatedFlag)
	if i < 0 {
		return args, false
	}
	return slices.Delete(slices.Clone(args), i, i+1), true
}

// useDedicated points the app at the dedicated VM.
func (a *App) useDedicated() {
	if a.dedicated {
		return
	}
	a.dedicated = true
	a.cfg.Name += "-dedicated"
	a.sshConfig = filepath.Join(a.dir, "ssh_config-dedicated")
}

func (a *App) dedicatedRecord(r repo, name string) string {
	return filepath.Join(a.dir, "dedicated", r.name, name)
}

func (a *App) isDedicated(r repo, name string) bool {
	_, err := os.Stat(a.dedicatedRecord(r, name))
	return err == nil
}

func (a *App) markDedicated(r repo, name string, on bool) {
	p := a.dedicatedRecord(r, name)
	if !on {
		_ = os.Remove(p)
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err == nil {
		_ = os.WriteFile(p, nil, 0o600)
	}
}

// dedicatedSessions lists the repository's sessions on the dedicated VM.
func (a *App) dedicatedSessions(r repo) []string {
	entries, _ := os.ReadDir(filepath.Join(a.dir, "dedicated", r.name))
	var names []string
	for _, e := range entries {
		if validName.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names
}

// checkDedicatedFree refuses a second session on the dedicated VM.
func (a *App) checkDedicatedFree() error {
	out, err := a.remote("tmux ls -F '#{session_name}' 2>/dev/null || true")
	if err != nil {
		return err
	}
	if busy := strings.Fields(out); len(busy) > 0 {
		return fmt.Errorf("the dedicated VM is busy with %s; end it first (spot attach, or spot rm, from its repository)", strings.Join(busy, ", "))
	}
	return nil
}
