# Repository instructions

`spot` is a Go CLI for the Mac that runs coding agents (Claude Code, Codex, agy, opencode) and builds on one GCP Spot VM.
`README.md` describes what it does, the setup and the security model; read it before changing behavior.

## Workflow

When asked for a change, do all of this without asking again:

1. Make the change, with tests for testable behavior.
2. Update the docs in the same change (see below).
3. Run `make check` (gofmt, `go vet`, shellcheck, the tests of both modules, a build) and fix every finding.
4. Rebuild the binary with `go build -o ~/.local/bin/spot .` and check the change live with `spot` when it touches the VM, sessions or the terminal.
5. Commit with explicit paths (never `git add -A`) and push to `main`.

CI (`.github/workflows/ci.yml`) runs `make check` on Linux and macOS for every push and pull request.

## Layout

- `main.go`: commands and help text.
- `session.go`: agent sessions (start, attach loop, resume, finish, removal) and the harness command lines.
- `drop.go`: the attach's terminal input, which uploads files dropped onto the terminal.
- `forward.go`: per-attach SSH master, port forwarding, `spot open`, the cua-driver socket.
- `run.go`, `git.go`: `spot run` snapshots and the VM's git mirrors.
- `vm.go`, `gcp.go`: creating, starting and stopping the VM, SSH config, network and firewall checks.
- `auth.go`, `iap.go`, `keychain_*.go`: the service account key, access tokens and the IAP tunnel.
- `vm/startup.sh`: the VM's startup script (installs, `spot-term`, `spot-exec`, `spot-run`, `spot-idle`, `spot-gc`, `spot-prune`).
- `budgetguard/`: the budget guard Cloud Run function, a module of its own.

## Rules

- `vm/startup.sh` runs at every boot; a change reaches the VM at its next start (`spot restart`).
  Installs inside the `version=` block run once per version: raise it when that block changes.
- Docs describe the code in the same commit: `README.md` for behavior, commands and security,
  the help text in `main.go` for commands, `KNOWN_ISSUES.md` for open issues (format at its top).
  A fix that removes a known issue deletes its entry.
- In Markdown, start a new line after every sentence.
- Tests assert full values with `assert.Equal`; no substring or fuzzy matching when the exact value is knowable.
- Error strings are lowercase without closing punctuation; messages for people go through `a.say`.
- Values read back from the VM end up in shell commands: validate them, and quote with `shellQuote`.
- Never commit binaries, credentials, `.env` files or `/docs/` (ignored; it holds private notes).
- Never put the user's project ID, email or other private details into code, docs, commits or requests to outside services.
