---
title: "P2: Add the SSH session token store and the ssh-authorized-keys, ssh-exec, and ssh-shell commands"
state: closed
author: keenan
created: 2026-11-17T17:40:39Z
labels:
  - p2
  - security
assignees:
  - keenan
---
Part of #302. Design: #268. Decisions: the comment on #268.

This is the authentication half of the front door, and the only part that adds a new write path outside `vole serve`.

## What it adds

- `forge/sshsession`: a token table on `instance.db` (`token_hash, account, credential_fp, repo, run_id, client, expires`). The token itself is never stored, only its SHA-256. One row per resolved key; the row is deleted when consumed, and `Prune` drops expired rows.
- `vole ssh-authorized-keys`: the `AuthorizedKeysCommand`. It resolves `--fingerprint` against the roster and the run-credential table and, on a hit, prints the client's key with a single-use token in a forced command. Empty output and exit 0 for an unknown, retired, or expired key, so sshd refuses before any Vole process runs.
- `vole ssh-exec`: the forced command. Reads `SSH_ORIGINAL_COMMAND` and `SSH_CONNECTION`, sends one framed request to the local socket, pumps stdin/stdout/stderr, and exits with the session's status.
- `vole ssh-shell`: the login shell of the `git` account. It refuses, always. The forced command means it is never reached; it exists so a bare `ssh git@host` fails at the shell boundary too.

## Decisions already taken (see #268)

- **Framed messages, not file-descriptor passing.** A length-prefixed handshake (`session`, `command`, `remote`) answered by `stdout`, `stderr`, and `exit` frames. Portable, testable over `net.Pipe`, keeps stderr separate, and pumping goroutines give backpressure. File-descriptor passing is the fallback if a profile argues for it.
- **60 second lifetime, single use, bearer capability.** Minted before the signature is verified, so it must not be usable on its own: the row records the client endpoint from sshd's `%C` token and `ssh-exec` sends `SSH_CONNECTION`, which the service compares. That is what closes the gap where a local user reads the token out of `/proc/<pid>/cmdline`.
- **Read-only, no migrations on the auth path.** `identity.Open` runs schema and migrations; `runs.Open` creates tables. Neither belongs in a command sshd runs before it knows who is connecting. Add reader opens that expose only the lookups this needs.
- **One small transaction, and only on a hit.** An unknown key is a read. A resolved key writes one row. Authenticating is not an audited administrative action, so nothing here touches the audit log.

## Acceptance criteria

- An unknown key, a retired account, and an expired run credential each produce no output line, and no row anywhere.
- A good key produces exactly one `restrict,command="..."` line carrying the client's key.
- A token is refused when it is expired, already consumed, or presented from a different client endpoint.
- `ssh-exec` propagates stderr separately from stdout and returns the session's exit status, including `129` for a usage error.
- `vole ssh-shell` cannot be made to run anything, including with `-c`.
- A test runs the real `ssh-exec` binary against a test listener, not only the in-process code.
- Both commands are registered in the **Internal** section of `cmd/vole/help.go` and `docs/cli.md` is regenerated; the `cli reference` step in `verify` fails otherwise.

## Deliberately not here

The socket listener, the sweeper ticker, and the configuration that turns the mode on belong to #{phase3}. This change can be reviewed and merged with the front door still off.

Related: #5 (SSH availability and host-key hardening) is the reason the token path gets its own tests rather than a happy-path case.
