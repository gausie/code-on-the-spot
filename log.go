package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// logger writes spot's rolling log, ~/.config/spot/log/spot.log: every
// command, what spot tells the user, reconnects, forwards, uploads and the
// error output of its ssh processes, so a failure can be traced afterwards.
var logger = slog.New(slog.DiscardHandler)

// logMax is the size at which spot.log moves to spot.log.1 (and that one to
// spot.log.2), so the log never takes more than about three times it.
const logMax = 10 << 20

// rollingLog appends each record to its file, opened per write: several spot
// processes (terminals, the SSH ProxyCommand) write the same log.
type rollingLog struct {
	path string
	mu   sync.Mutex
}

func (l *rollingLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if fi, err := os.Stat(l.path); err == nil && fi.Size() > logMax {
		_ = os.Rename(l.path+".1", l.path+".2")
		_ = os.Rename(l.path, l.path+".1")
	}
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return len(p), nil // the log must never break a command
	}
	defer f.Close()
	_, _ = f.Write(p)
	return len(p), nil
}

// setupLog points logger at the rolling log in dir.
func setupLog(dir string, args []string) {
	logDir := filepath.Join(dir, "log")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return
	}
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	logger = slog.New(slog.NewTextHandler(&rollingLog{path: filepath.Join(logDir, "spot.log")}, nil)).
		With("pid", os.Getpid(), "cmd", cmd)
}

// lineLog logs each line written to it, for the stderr of ssh processes
// whose messages must stay off the terminal.
type lineLog struct {
	msg   string
	attrs []any
	mu    sync.Mutex
	buf   []byte
}

func logLines(msg string, attrs ...any) *lineLog { return &lineLog{msg: msg, attrs: attrs} }

func (l *lineLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		if line := strings.TrimSpace(string(l.buf[:i])); line != "" {
			logger.Warn(l.msg, append(slices.Clip(l.attrs), "line", line)...)
		}
		l.buf = l.buf[i+1:]
	}
}
