package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

// spot dash shows the VM and the sessions of every known repository
// (repos.go) in a screen made for a phone: tap a session to attach, detach
// to come back to the list.

type dashSession struct {
	Name     string    `json:"name"`
	Status   string    `json:"status"`
	Harness  string    `json:"harness"`
	Helpers  []string  `json:"helpers,omitzero"`
	LastUsed time.Time `json:"last_used"`
}

type dashRepo struct {
	Name     string        `json:"name"`
	Root     string        `json:"-"`
	Sessions []dashSession `json:"sessions"`
	Err      string        `json:"-"`
}

type dashVM struct {
	Status      string // GCE's, such as RUNNING or TERMINATED; "" when not created
	Machine     string
	Zone        string
	IdleMinutes int
}

type dashData struct {
	VM    dashVM
	Repos []dashRepo
	// AsOf is set when the sessions come from the cache: when they were read.
	AsOf time.Time
	Err  string
}

// dashCache is the last list read from a running VM, shown while it is
// stopped.
type dashCache struct {
	At    time.Time  `json:"at"`
	Repos []dashRepo `json:"repos"`
}

func (a *App) dashCachePath() string { return filepath.Join(a.dir, "dash.json") }

// dashLoad reads the VM's status from the GCE API and, when it runs, the
// sessions over SSH. It never starts the VM.
func (a *App) dashLoad(ctx context.Context) (d dashData) {
	defer func() {
		// The list must survive whatever goes wrong here.
		if p := recover(); p != nil {
			d.Err = fmt.Sprint("load: ", p)
		}
	}()
	d.VM = dashVM{Machine: a.cfg.Machine, Zone: a.cfg.Zone, IdleMinutes: a.cfg.IdleMinutes}
	repos := knownRepos(a.dir, a.cfg.Repos, true)
	for _, r := range repos {
		d.Repos = append(d.Repos, dashRepo{Name: r.name, Root: r.root})
	}
	inst, err := a.instance(ctx)
	if err != nil {
		d.Err = err.Error()
		d.VM.Status = "UNKNOWN"
	} else if inst != nil {
		d.VM.Status = inst.Status
		d.VM.Machine = filepath.Base(inst.MachineType)
	}
	if inst != nil && inst.Status == "RUNNING" {
		a.allowStart = false
		if err := a.ensureUp(ctx); err != nil {
			d.Err = err.Error()
		} else {
			for i, r := range repos {
				list, err := a.sessions(r)
				if err != nil {
					d.Repos[i].Err = err.Error()
				}
				for _, s := range list {
					used, _ := time.Parse("2006-01-02T15:04Z", s.lastUsed)
					d.Repos[i].Sessions = append(d.Repos[i].Sessions, dashSession{Name: s.name, Status: s.status,
						Harness: s.harness, Helpers: s.helpers, LastUsed: used})
				}
			}
			if data, err := json.Marshal(dashCache{At: time.Now(), Repos: d.Repos}); err == nil {
				if err := writePrivate(a.dashCachePath(), data); err != nil {
					logger.Warn("dash cache", "err", err)
				}
			}
			return d
		}
	}
	var c dashCache
	if data, err := os.ReadFile(a.dashCachePath()); err == nil && json.Unmarshal(data, &c) == nil {
		d.AsOf = c.At
		applyCache(&d, c, d.VM.Status == "RUNNING")
	}
	return d
}

// applyCache fills the known repositories' sessions from the cache. On a
// stopped VM nothing runs.
func applyCache(d *dashData, c dashCache, vmRunning bool) {
	for i, r := range d.Repos {
		for _, cr := range c.Repos {
			if cr.Name != r.Name {
				continue
			}
			for _, s := range cr.Sessions {
				if s.Status == "running" && !vmRunning {
					s.Status = "stopped"
				}
				d.Repos[i].Sessions = append(d.Repos[i].Sessions, s)
			}
		}
	}
}

// tailBuffer keeps the end of a child's error output, for the header.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4096 {
		t.buf = t.buf[len(t.buf)-4096:]
	}
	return len(p), nil
}

// lastLine is the last line spot printed, without its prefix.
func (t *tailBuffer) lastLine() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(bytes.ReplaceAll(t.buf, []byte("\r"), nil))), "\n")
	return strings.TrimPrefix(strings.TrimSpace(lines[len(lines)-1]), "spot: ")
}

// dash runs the dashboard until it quits.
func (a *App) dash(ctx context.Context) error {
	// Messages of the loads (a.say, ssh) would draw over the screen: they go
	// to the log while it shows. Children get the terminal's stderr.
	stderr := os.Stderr
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	copied := make(chan struct{})
	go func() { _, _ = io.Copy(logLines("dash"), pr); close(copied) }()
	os.Stderr = pw
	defer func() {
		os.Stderr = stderr
		_ = pw.Close()
		<-copied
		_ = pr.Close()
	}()
	m := newDashModel(dashDeps{
		load: func() dashData { return a.dashLoad(ctx) },
		head: func(root string) string {
			out, _ := gitOut(root, "log", "-1", "--format=%h %s")
			return out
		},
		run: func(root string, args []string) tea.Cmd {
			// Not tied to ctx: a closed terminal hangs the child up too, and it
			// cleans up after itself, which a kill would cut short.
			cmd := exec.Command(a.exe, args...)
			cmd.Dir = root
			tail := &tailBuffer{}
			cmd.Stderr = io.MultiWriter(stderr, tail)
			logger.Info("dash runs", "args", args, "dir", root)
			return tea.ExecProcess(cmd, func(err error) tea.Msg {
				msg := ""
				if err != nil {
					msg = cmp.Or(tail.lastLine(), err.Error())
				}
				return dashDoneMsg{err: msg}
			})
		},
		now: time.Now,
	})
	_, err = tea.NewProgram(m, tea.WithContext(ctx)).Run()
	if ctx.Err() != nil {
		return nil // the terminal closed
	}
	return err
}
