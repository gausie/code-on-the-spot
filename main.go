// Command spot runs coding agents and builds on a shared GCP Spot VM.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"google.golang.org/api/compute/v1"
)

const usage = `spot runs coding agents and builds on a shared GCP Spot VM.

  spot claude|codex|agy|opencode [name] [-- args]  new session: worktree on the VM from HEAD, harness in tmux
  spot shell [name] [-- args]                      new session like the above, with a bash shell instead of a harness
  spot attach [name]                               reattach from any terminal; wakes the VM and resumes the conversation
  spot ls                                          sessions of the current repository: running, stopped or exited
  spot rm <name>                                   discard a session's worktree and branch on the VM
  spot run [--] <cmd...>                           run a command on the VM against the current working tree
  spot open <vm-port> [local-port]                 forward a VM port to the Mac and open it in the browser
  spot up | status                                 start or inspect the VM
  spot down | restart [--force]                    stop, or stop and start, the VM; refuses while a terminal is attached
  spot ssh [cmd]                                   shell on the VM
  spot login claude|codex|agy|opencode             sign a harness in on the VM (once)
  spot auth < key.json                             store the service account key in the login Keychain

While attached, ports listening on the VM (1024-10000) are forwarded to the
same localhost port on the Mac, and the Mac's cua-driver is available to the
agent on the VM. The VM stops itself after idle_minutes without activity.
Config: ~/.config/spot/config.json.
`

// App holds what every command needs.
type App struct {
	cfg       Config
	dir       string
	sshConfig string
	gce       *compute.Service
	exe       string // this binary, for the SSH ProxyCommand
	// allowStart lets ensureUp start a stopped VM; a reconnect clears it
	// until it knows the VM was preempted or the user asked.
	allowStart bool
}

func (a *App) say(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "spot: "+format+"\n", args...)
}

func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:@,+") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, s := range args {
		quoted[i] = shellQuote(s)
	}
	return strings.Join(quoted, " ")
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	code, err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "spot:", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

func run(ctx context.Context, args []string) (int, error) {
	if len(args) == 0 || slices.Contains([]string{"-h", "--help", "help"}, args[0]) {
		fmt.Print(usage)
		return 0, nil
	}
	dir, err := configDir()
	if err != nil {
		return 1, err
	}
	cfg, err := loadConfig(dir)
	if err != nil {
		return 1, fmt.Errorf("config: %w", err)
	}
	switch {
	case args[0] == "auth" && len(args) == 1:
		return 0, storeKey(ctx, cfg, dir, os.Stdin)
	case args[0] == "tunnel" && len(args) == 5:
		// The SSH ProxyCommand; not for people. It names the VM itself, so a
		// config edit cannot redirect a running attach to another VM.
		if err := tunnel(ctx, dir, args[1], args[2], args[3], args[4]); err != nil {
			return 1, err
		}
		return 0, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return 1, err
	}
	gce, err := newCompute(ctx, cfg, dir)
	if err != nil {
		return 1, err
	}
	a := &App{cfg: cfg, dir: dir, sshConfig: filepath.Join(dir, "ssh_config"), gce: gce, exe: exe, allowStart: true}
	cmd, rest := args[0], args[1:]

	switch {
	case slices.Contains(harnesses, cmd):
		var name string
		if len(rest) > 0 && rest[0] != "--" {
			name, rest = rest[0], rest[1:]
		}
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		if name != "" {
			if err := checkName(name); err != nil {
				return 2, err
			}
		}
		return 0, a.startSession(ctx, cmd, name, rest)
	case cmd == "attach" && len(rest) <= 1:
		r, err := currentRepo()
		if err != nil {
			return 1, err
		}
		if err := a.ensureUp(ctx); err != nil {
			return 1, err
		}
		name := ""
		if len(rest) == 1 {
			name = rest[0]
			if err := checkName(name); err != nil {
				return 2, err
			}
		} else if name, err = a.pickSession(r); err != nil {
			return 1, err
		}
		return 0, a.attachLoop(ctx, r, name)
	case cmd == "ls" || cmd == "rm" && len(rest) == 1:
		if cmd == "rm" {
			if err := checkName(rest[0]); err != nil {
				return 2, err
			}
		}
		r, err := currentRepo()
		if err != nil {
			return 1, err
		}
		if err := a.ensureUp(ctx); err != nil {
			return 1, err
		}
		if cmd == "ls" {
			return 0, a.listSessions(r)
		}
		return 0, a.removeSession(r, rest[0], true, "")
	case cmd == "run":
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			return 2, fmt.Errorf("usage: spot run [--] <cmd...>")
		}
		return a.run(ctx, rest)
	case cmd == "open" && len(rest) >= 1 && len(rest) <= 2:
		remotePort, err := strconv.Atoi(rest[0])
		if err != nil {
			return 2, fmt.Errorf("usage: spot open <vm-port> [local-port]")
		}
		localPort := remotePort
		if len(rest) == 2 {
			if localPort, err = strconv.Atoi(rest[1]); err != nil {
				return 2, fmt.Errorf("usage: spot open <vm-port> [local-port]")
			}
		}
		return 0, a.open(ctx, remotePort, localPort)
	case cmd == "up":
		return 0, a.ensureUp(ctx)
	case (cmd == "down" || cmd == "restart") && len(rest) <= 1:
		force := len(rest) == 1
		if force && rest[0] != "--force" {
			break
		}
		if err := a.down(ctx, force); err != nil {
			return 1, err
		}
		if cmd == "down" {
			return 0, nil
		}
		return 0, a.ensureUp(ctx)
	case cmd == "status":
		return 0, a.status(ctx)
	case cmd == "ssh":
		if err := a.ensureUp(ctx); err != nil {
			return 1, err
		}
		flags := []string{"-t"}
		ssh := a.ssh(flags, shellJoin(rest))
		ssh.Stdin, ssh.Stdout, ssh.Stderr = os.Stdin, os.Stdout, os.Stderr
		return 0, ssh.Run()
	case cmd == "login" && len(rest) == 1:
		if err := a.ensureUp(ctx); err != nil {
			return 1, err
		}
		return 0, a.login(rest[0])
	}
	fmt.Fprint(os.Stderr, usage)
	return 2, nil
}
