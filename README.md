# code on the spot

`spot` runs coding agents (Claude Code, Codex, Antigravity) and your builds on one GCP Spot VM instead of your Mac.
Compilation, tests, Docker and the Go build cache stay off the laptop,
the agents keep working while the Mac sleeps or is offline,
and the VM stops itself when nothing is happening.

```
spot claude            # new Claude Code session on the VM, in a git worktree of the current repo
spot attach            # come back to it later, from any terminal
spot run go test ./... # run a command on the VM against your working tree
```

A 16 vCPU / 64 GiB Spot VM costs about $0.16 per hour in `europe-west4`,
and it runs only while you use it.

## How it works

- One Spot VM (`n4-standard-16` in `europe-west4-a` by default) with termination action STOP,
  reached only through SSH inside Google's Identity-Aware Proxy (IAP) tunnel.
  It has no public IP; outbound traffic goes through Cloud NAT.
- A persistent `/data` disk that survives stops, preemption and recreating the VM.
  It holds bare git mirrors, worktrees, `GOCACHE`, `GOMODCACHE`, the golangci-lint and npm caches, and Docker's data.
- `GOFLAGS=-trimpath` on the VM.
  Without it Go keys build cache entries by each package's absolute directory,
  so every worktree would compile and store the whole repository again.
- Each agent session is a git worktree on the VM with the harness running in tmux.
  Your terminal is only a window into it.
- A systemd timer on the VM powers it off after `idle_minutes` (20) without activity:
  no running `spot run` job, no tmux output or keystrokes, and load below 1.5.
  As a safety net against anything that fakes activity, it also powers off `max_hours` (24) after the last keystroke,
  so unattended agents can work through the night.
- Before every idle power-off, and hourly, `spot-prune` removes empty sessions and Go build cache, golangci-lint cache
  and Docker images created more than 3 days ago that no container uses; the Go module and npm caches stay warm.
  Above 80% disk use, and while no `spot run` job is running, it empties the build caches and all unused Docker images,
  containers and networks. Docker volumes are kept.
- The GitHub token from `gh auth token` is copied into `/run` (RAM) on every connect,
  so agents on the VM can fetch, push and open pull requests.
  The VM has no Google service account.

## Commands

```
spot claude|codex|agy [name] [-- args]  new session: worktree on the VM from HEAD, harness in tmux
spot attach [name]                      reattach from any terminal; wakes the VM and resumes the conversation
spot ls                                 sessions of the current repository: running, stopped or exited
spot rm <name>                          discard a session's worktree and branch on the VM
spot run [--] <cmd...>                  run a command on the VM against the current working tree
spot open <vm-port> [local-port]        forward a VM port to the Mac and open it in the browser
spot up | down | status                 start, stop or inspect the VM
spot ssh [cmd]                          shell on the VM
spot login claude|codex|agy             sign a harness in on the VM (once)
```

### Sessions

`spot claude` pushes the local `HEAD` to the VM as branch `spot/<name>` (without running local git hooks),
adds a worktree in `/data/work/<repo>/<name>`, copies the git-ignored files listed in `.worktreeinclude` (such as `.env`),
and attaches your terminal to the harness running in tmux.
Session names are letters, digits, `-` and `_`; without one, spot uses the date and time.
Detaching (`Ctrl-b d`) leaves the agent running.

When the harness exits, spot moves `spot/<name>` to the worktree's `HEAD`, fetches it into the local branch `spot/<name>`,
and removes the worktree unless it holds uncommitted changes.
Claude resumes by the session ID spot chose at launch, Codex and agy by the most recent conversation in the worktree.

| Situation | What happens |
|---|---|
| Network drop or laptop sleep while attached | The agent keeps working on the VM; the terminal reconnects by itself once the network is back. |
| Terminal closed or Mac restarted | The agent keeps working, like after a detach. `spot attach [name]` reconnects from any terminal. |
| Agent done and nothing else running | After 20 idle minutes the watchdog powers the VM off; sessions become `stopped`. |
| VM preempted while attached | The terminal starts the VM again and resumes the conversation by itself. |
| VM stopped by the idle watchdog while attached | The terminal waits for Enter before waking it, so an open terminal does not undo the idle stop. |
| `spot attach` on a stopped session | Wakes the VM, starts the harness with its resume command and attaches. |
| Harness quit by itself | spot fetches the commits and removes a clean worktree; with uncommitted changes the session stays resumable. If no terminal was attached, the next `spot attach` does it. |
| Session nobody comes back to | The hourly `spot-gc` on the VM removes sessions that are not running and hold nothing (no changes, no commits beyond the base): at once when the harness exited, after 7 days when stopped. Sessions with work stay until `spot attach` collects it or `spot rm` discards it. |
| `spot run` worktree unused for 14 days | Removed by `spot-gc`. |

The exit marker is written only when the harness exits with a status below 128.
A harness killed by a signal (VM shutdown, preemption) leaves none, so its session is resumed rather than finished.

### spot run

`spot run` snapshots the working tree (including uncommitted and untracked files, using a copy of the index),
checks it out in a worktree that belongs to the local checkout, and runs the command there with the exit code passed through.
Ignored files (dependencies, build outputs) stay in the worktree, so they stay warm between runs;
untracked files that are not ignored are removed before the next run.
An overlapping run from the same checkout gets a worktree of its own, up to 8 at a time.

### Ports and the Mac's browser

While a terminal is attached, every TCP port from 1024 to 10000 that listens on `127.0.0.1`, `::1` or all interfaces of the VM
is forwarded to the same port on the Mac's `127.0.0.1`,
and tmux shows a line like `spot: VM port 3000 is at http://localhost:3000`.
A Mac port that is already taken is reported and retried; `spot open <vm-port> <local-port>` forwards it elsewhere and opens the browser.

With [cua-driver](https://github.com/trycua/cua) running on the Mac, the agents on the VM can use the Mac's desktop and Chrome like a local agent:
Claude Code, Codex and agy on the VM have a `cua-driver` MCP server that talks to the Mac's daemon through the attached terminal's SSH connection.
spot installs the Mac's cua-driver version on the VM, because the proxy refuses a daemon of another version.
An agent can open the forwarded pages in a separate, driver-owned Chrome profile (`browser_prepare` with `allow_launch: true`) without any grant.
spot's guidance on the VM (`~/.claude/CLAUDE.md`, `~/.codex/AGENTS.md`, `~/.gemini/GEMINI.md`) tells the agents to use that profile
and to use your own profile only when a task needs your signed-in sessions.
To let agents use your own signed-in Chrome profile, run the daemon with `--grant existing-profile`;
`contrib/dev.spot.cua-driver.plist` starts it that way at every login:

```
cua-driver stop
cp contrib/dev.spot.cua-driver.plist ~/Library/LaunchAgents/
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dev.spot.cua-driver.plist
```

Chrome asks once to allow remote debugging.
Anything running as the agent's user on the VM can then act as you in that browser while a terminal is attached.

## Install

Requirements on the Mac: Go, the [gcloud CLI](https://cloud.google.com/sdk/docs/install), `gh` signed in to GitHub, and git.

```
git clone https://github.com/jensneuse/code-on-the-spot && cd code-on-the-spot
go build -o ~/.local/bin/spot .
```

## GCP setup

spot expects a GCP project of its own: it deletes the default network's permissive firewall rules.

1. Create a gcloud configuration and a project, and link a billing account:

   ```
   gcloud config configurations create spot
   gcloud auth login
   gcloud projects create <project-id>
   gcloud billing projects link <project-id> --billing-account=<billing-account-id>
   gcloud --configuration=spot services enable compute.googleapis.com iap.googleapis.com --project=<project-id>
   ```

2. Write `~/.config/spot/config.json` (the first `spot` command writes it with defaults and asks for `project`; edit `gcloud_config`, `project` and `zone`):

   ```json
   {
     "gcloud_config": "spot",
     "project": "<project-id>",
     "zone": "europe-west4-a",
     "name": "spot",
     "machine": "n4-standard-16",
     "disk_type": "hyperdisk-balanced",
     "boot_gb": 50,
     "data_gb": 200,
     "idle_minutes": 20,
     "max_hours": 24
   }
   ```

3. `spot up` creates the firewall rule, Cloud NAT, the data disk and the VM.
   The first boot installs Go, Node, Docker and the three harnesses (about 5 minutes).
4. `spot login claude`, `spot login codex` and `spot login agy` sign the harnesses in on the VM (once; the logins live on the boot disk).

Changing the machine type of an existing VM: `spot down`, then
`gcloud --configuration=spot compute instances set-machine-type spot --machine-type=<type> --zone=<zone>`,
and update `machine` in the config.

### Budget guard (optional)

A budget on the billing account, counted before credits, sends its notifications to the Pub/Sub topic `spot-budget`.
The Cloud Run function in `budgetguard/` stops every VM labelled `spot=vm` once spend reaches the budget,
and sets the project metadata key `spot-budget-exceeded`.
While that key is set, `spot up` refuses to start the VM and the idle watchdog powers it off.
It stops the VMs first and then sets the key, so a failure to set the key never leaves the VM running.
The function clears the key with the first notification of the next period and ignores late notifications from older periods.

```
P=<project-id>; SA=spot-budget-guard@$P.iam.gserviceaccount.com
gcloud --configuration=spot services enable billingbudgets.googleapis.com pubsub.googleapis.com \
  cloudfunctions.googleapis.com run.googleapis.com cloudbuild.googleapis.com --project=$P
gcloud --configuration=spot pubsub topics create spot-budget --project=$P
gcloud --configuration=spot iam service-accounts create spot-budget-guard --project=$P
gcloud --configuration=spot projects add-iam-policy-binding $P --member=serviceAccount:$SA --role=roles/compute.instanceAdmin.v1
# Setting project metadata (the flag) requires acting as the project's service accounts.
gcloud --configuration=spot projects add-iam-policy-binding $P --member=serviceAccount:$SA --role=roles/iam.serviceAccountUser
cd budgetguard && gcloud --configuration=spot functions deploy spot-budget-guard --gen2 \
  --project=$P --region=europe-west4 --runtime=go127 --source=. --entry-point=Guard \
  --trigger-http --no-allow-unauthenticated --service-account=$SA \
  --set-env-vars=PROJECT=$P --memory=256Mi --max-instances=1
gcloud --configuration=spot run services add-iam-policy-binding spot-budget-guard --region=europe-west4 --project=$P \
  --member=serviceAccount:$SA --role=roles/run.invoker
gcloud --configuration=spot pubsub subscriptions create spot-budget-guard --project=$P --topic=spot-budget \
  --push-endpoint=<function URL> --push-auth-service-account=$SA
gcloud --configuration=spot billing budgets create --billing-account=<billing-account-id> --display-name=spot \
  --budget-amount=100USD --calendar-period=month --credit-types-treatment=exclude-all-credits \
  --threshold-rule=percent=0.5 --threshold-rule=percent=0.9 --threshold-rule=percent=1.0 \
  --notifications-rule-pubsub-topic=projects/$P/topics/spot-budget
```

The budget's currency must match the billing account's.
Test it with `gcloud pubsub topics publish spot-budget --message='{"budgetAmount":100,"costAmount":1,"costIntervalStart":"2026-01-01T00:00:00Z"}'`
and read the function's log.

## Security

Every connection between the Mac and the VM is SSH inside Google's IAP TCP tunnel (TLS), authenticated twice:
IAP checks your Google identity, SSH checks spot's key and the VM's pinned host key.
Nothing on the VM is reachable from the internet.

- The VM has no public IP; Cloud NAT (`spot-nat`) gives it outbound access and allows no inbound connections.
- Firewall: the only ingress rule allows TCP 22 from Google's IAP range `35.235.240.0/20` to VMs tagged `spot-ssh`.
  spot deletes the default network's rules that open SSH, RDP and ICMP and every port inside the network.
- SSH: spot's own ed25519 key is the only key the VM accepts (instance `ssh-keys` reconciled on every connect, `block-project-ssh-keys`, OS Login off).
  Host keys are pinned once per instance: spot reads them from the VM's guest attributes through the authenticated Compute API
  on first contact and connects with `StrictHostKeyChecking yes` and no global known hosts.
- Connections: short commands share one SSH connection keyed by the instance ID.
  Every attached terminal has its own SSH master that carries its port forwards and the cua-driver socket;
  detaching stops it, which ends every forwarded stream.
  `spot open` has its own connection and checks that the Mac port is free before it opens the browser.
  Port forwards bind to `127.0.0.1` on the Mac.
- cua-driver: while a terminal is attached, the Mac's daemon socket is forwarded to `/run/spot/cua-<id>.sock`
  and `/run/spot/cua-driver.sock` links to it (mode 600, in the `spot` user's mode 700 `/run/spot`).
  Detaching removes it at once.
  When the connection drops instead (sleep, network loss), sshd closes the VM side after 45 seconds without keepalive replies.
- Session names and session state read back from the VM are validated before they reach a shell command,
  and tmux sessions are addressed by exact name.
- `spot run` stages its snapshot with git hooks and fsmonitor disabled.
  An `origin` URL with a token or password in it is refused instead of being stored in the VM's mirror.
- Credentials on the VM: the GitHub token lives in RAM (`/run/spot`, gone on every stop).
  The harness logins live in the `spot` user's home on the boot disk.
  The VM has no Google service account, so its metadata server hands out no Google credentials.
- The budget guard accepts only authenticated pushes from its own service account.
  It acts on any well-formed message on its topic, so anyone who may publish there (project owners and editors,
  and the billing service) can stop the VM or clear the flag; keep the project to yourself.
- On the Mac, `~/.config/spot` is mode 700; the private key, cached access token and config are mode 600.

Accepted trade-offs:

- The `spot` user has passwordless sudo and Docker access; the VM is a single-user machine and all sessions share one trust domain.
- The GitHub token is exported as `GH_TOKEN` on the VM so agents can push and open pull requests;
  any code an agent runs there can read it. Use a fine-grained token if that is too broad.
- Ports forwarded to the Mac are reachable by every account on the Mac (TCP loopback has no owner check); spot assumes a single-user Mac.
- `.worktreeinclude` in the checked-out branch decides which ignored files are copied to the VM.
- Toolchains and harnesses are installed from their latest releases on first boot, over HTTPS, without pinned digests.

Open issues are listed in `KNOWN_ISSUES.md`.
