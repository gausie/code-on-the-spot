# Known issues

Findings from code reviews that are not fixed yet.
Each entry scores likelihood and impact from 1 to 10.

## Sessions

### A failed session start leaves a half-initialized session
- Where: `session.go` (`startSession`)
- Scores: likelihood 3, impact 5
- The state file is written before the `.worktreeinclude` files are copied and the harness starts.
  When either step fails, the next `spot <harness> <name>` finds the session and resumes it without the copied files.
  Workaround: `spot rm <name>` and start again.

### Codex and agy resume without the session's arguments
- Where: `session.go` (`session.command`)
- Scores: likelihood 4, impact 3
- `codex resume --last` and `agy --continue` drop the arguments the session was started with; Claude keeps them.

### Stopped sessions age by the state file's modification time
- Where: `vm/startup.sh` (`spot-gc`)
- Scores: likelihood 3, impact 4
- `spot-gc` removes an empty stopped session 7 days after its state file was last touched (at launch), not 7 days after it stopped.
  Only sessions without changes or commits are affected.

### Two terminals that see the same harness exit can both finish it
- Where: `session.go` (`attachLoop`, `finish`)
- Scores: likelihood 2, impact 5
- When one terminal keeps a dirty session (removing the exit marker), the other may relaunch the harness;
  for a clean session the other retries the removed session and reports a failure.

## Connections

### Killing spot with SIGKILL leaves its SSH master running
- Where: `forward.go` (`startForwarding`)
- Scores: likelihood 2, impact 6
- The attach's SSH master and its forwards (including the cua-driver socket) live on until the Mac sleeps or the network drops.
  Closing the terminal or Ctrl-C end it.

### `spot open` can lose a race for the Mac port
- Where: `forward.go` (`open`)
- Scores: likelihood 1, impact 5
- Between checking that the Mac port is free and SSH binding it, another process could bind the port and receive the browser visit.

### A dropped transport can leave the cua-driver link on a dead socket
- Where: `forward.go` (`forwarding.cleanup`)
- Scores: likelihood 2, impact 5
- With two terminals attached, the link points at the newer one's socket.
  If that connection drops instead of detaching, the link is not moved back to the older terminal's socket until it reattaches.

### A preemption from before an idle stop can wake the VM
- Where: `session.go` (`waitForReconnect`)
- Scores: likelihood 2, impact 6
- spot looks for a preemption since it attached; when the Mac slept through a preemption, a restart by another terminal and
  a later idle stop, it treats the stop as a preemption and starts the VM again.

### An interrupted `spot run` without a terminal keeps running on the VM
- Where: `run.go`, `vm/startup.sh` (`spot-exec`)
- Scores: likelihood 3, impact 4
- Without `-t` the remote command gets no hangup when the Mac side goes away, so it runs to completion and keeps the VM awake meanwhile.

## VM and project

### spot trusts an existing VM, disk, router and firewall rule by name
- Where: `vm.go` (`ensureUp`), `gcp.go` (`createInstance`, `checkNAT`, `checkFirewall`)
- Scores: likelihood 2, impact 7
- spot expects a project of its own; in a shared project a same-named resource would be adopted and reconfigured.

### Two terminals running spot for the very first time race on the SSH key
- Where: `vm.go` (`sshKey`)
- Scores: likelihood 1, impact 4
- Both could generate a key; the VM may enroll the one that was overwritten. Remove `~/.config/spot/id_ed25519*` and run `spot up` again.

### External IPv6 is not checked
- Where: `gcp.go` (`dropPublicIP`)
- Scores: likelihood 1, impact 6
- spot removes IPv4 access configs only; the default network is IPv4-only, so this matters only for a custom dual-stack network.

### A NAT that does not cover the VM's subnet
- Where: `gcp.go` (`checkNAT`, `dropPublicIP`)
- Scores: likelihood 1, impact 7
- spot checks that its router has a NAT, not which subnets it covers; a hand-edited NAT can leave the VM without internet access.

### A VM from an older spot needs a restart before it is ready
- Where: `vm.go` (`waitReady`)
- Scores: likelihood 3, impact 5
- A running VM created before host keys were published through guest attributes times out in `spot up`;
  `spot down` and `spot up` fix it.

## spot run

### Submodules, unborn branches and stale includes
- Where: `run.go` (`snapshot`), `git.go` (`copyIncludes`)
- Scores: likelihood 3, impact 5
- Snapshots record submodule commits but not dirty submodules, and the VM worktree does not initialize submodules.
  A repository without a first commit cannot be snapshotted.
  A file removed from `.worktreeinclude` (or deleted on the Mac) stays in the VM worktree.

### Configured git clean filters run during snapshots
- Where: `run.go` (`snapshot`)
- Scores: likelihood 1, impact 6
- Hooks and fsmonitor are disabled, but clean filters named in `.gitattributes` run when your git config defines them.

## Budget guard

### A late notification from the previous period after a reset
- Where: `budgetguard/guard.go` (`decide`)
- Scores: likelihood 2, impact 5
- Once the flag is cleared, a delayed over-budget notification from the previous month sets it again and stops the VM;
  the next notification of the current month clears it.

## Credentials

### A tunnel cannot reconnect with an expired token
- Where: `auth.go` (`tunnel`)
- Scores: likelihood 3, impact 5
- gcloud reads the token file once and never refreshes it, and IAP checks the token again when the tunnel reconnects after a network drop.
  A tunnel gets a token with at least 50 minutes left; a drop after that ends the connection.
  An attach reconnects on its own with a new token; `spot open` and a long `spot ssh` or `spot run` must be started again.

### The key is not pinned to the login keychain
- Where: `keychain_darwin.go` (`loadKey`, `saveKey`)
- Scores: likelihood 2, impact 6
- spot uses the default keychain and the search list; with another default keychain the key is stored there,
  and an item of the same service and project in another unlocked keychain would be read or updated instead.

### A token minted during a key rotation can be cached after it
- Where: `auth.go` (`storeKey`, `keyTokenSource`)
- Scores: likelihood 1, impact 4
- A spot command that minted a token from the old key while `spot auth` ran can write it to the cache after `spot auth` removed it.
  The token stays valid until it expires (at most an hour), as Google keeps tokens of deleted keys valid until then.
