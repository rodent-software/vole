---
title: "Serve the front door from vole serve"
state: merged
author: keenan
base: main
head: c5f2c5d49be1d35a0a54fd70029ac9311647194e
head_ref: ssh-front-door-serve
closes:
  - 01M7N9HKNVYC1SC53W886BF8Z7
created: 2026-11-17T21:01:56Z
merged_base: e075258f0e4456f654680eeb7ba246e80d6c9a97
merged_head: c5f2c5d49be1d35a0a54fd70029ac9311647194e
merged_by: keenan
merged_at: 2026-11-17T22:02:11Z
---
## Why

#304 minted the token and printed the forced command, but nothing was listening. This is the other half: `vole serve` accepts the request over a Unix socket, consumes the token, and runs the verb through the same dispatch the built-in listener uses.

## One switch, and the socket path stays in one place

`ssh_listen`:

| value | what `serve` binds |
|---|---|
| `"tcp"` (default) | `ssh_addr`, exactly as today |
| `"socket"` | `ssh_socket`; no TCP SSH listener |
| `"none"` | nothing |

The design's earlier sketch was an address with a scheme (`"unix:/run/vole/ssh.sock"`), which would have duplicated the path that #304 already put in `ssh_socket` and that `vole ssh-exec` has to read. So the mode is its own field and the path stays where it was defined. That is the one deviation from the Phase 0 table, and it is the reason for it.

In socket mode `ssh_addr` is *only* the host and port clone URLs carry, and validation now refuses another port there. The mode exists so a clone URL has no port; leaving `ssh_addr` at 2222 would publish links that cannot work, silently.

## What changed

- `server/ssh/local.go`: `ServeLocal`, `handleLocal`, the token sweeper, and `localSession` (the framed `Session`: split writes, one lock for stdout/stderr/exit, EOF on the stdin-end frame).
- `server/ssh/server.go`: the accept loop is shared by both transports (`accept`), so the connection cap, per-connection accounting, and shutdown wait are the same work; `listeners` is now a slice so `Close` ends every socket and removes the file behind a Unix one.
- `ssh.New`: a front-door instance reads `ssh_public_host_key_file` into the same `hostKey` field a lease carries, and creates no private key it would never present. `Serve` refuses when there is no signer.
- `server/server.go`: `sshListener()` picks the bind from the mode; `listenFrontDoor` creates the socket at `0660`, replaces a stale file only after dialling it to be sure nothing answers, and never removes something that is not a socket.
- `forge/config`: `ssh_listen`, `ssh_user`, `ssh_public_host_key_file`, their validation, and constants for the three modes.
- `server/web`: clone URLs use `ssh_user`; the status page lists the three new settings (the test that every TOML field is presented caught them, as designed).
- `docs/configuration.md` and the settings reference say what the three modes mean, and that the sshd configuration is the operator's.

`ssh_session` rows now also carry the presented key fingerprint (`key_fp`), so a front-door session reports the same identity detail the built-in path reports in `VOLE_KEY_ID`.

## Verification

- `gofmt -l .` clean; `go vet ./...`, `go build ./...` clean.
- `CGO_ENABLED=1 go test -tags sqlite_fts5 -race -count=1 ./...` — pass.
- `./vole workflow check` — 3 workflows ok.
- `./vole workflow run verify` — **passed, all steps**, in the workflow image.

The test worth reading is `TestBothTransportsAnswerTheSameWay` in `server/ssh/frontdoor_test.go`. It starts the local listener *beside* the built-in one on the same server, mints a token per request, and drives each command through `sshwire.Exec` — the same client code `vole ssh-exec` runs — then compares stdout, stderr, and exit status against a real SSH session. Nine cases: `vole-whoami`, `vole-roster`, `git-upload-pack`, `git-receive-pack`, `vole-admin account list`, `vole-run-list`, `vole-channel list`, a refused verb, and a job credential refused the admin API. They all pass byte for byte.

Also covered: unknown / wrong-endpoint / spent / commandless requests (`TestFrontDoorRefusesUnusableTokens`, including that a wrong-endpoint token is spent rather than left alive); frame splitting and stream separation over a pipe; sshd's host key in a lease and no private key created; startup refused when that file is missing or is not a key; `Serve` refused without a signer; and the socket's mode, stale file, and live-file cases.

## Not here

Packaging (the `git` account, `tmpfiles.d`, the unit, the sshd drop-in) and the deployment templates are #306. The documentation, migration and rollback are #307. The design doc's acceptance criteria about "no port in a clone URL" cannot be demonstrated end to end until #306 ships the drop-in; everything above them is now in place.

Closes #305. Part of #302.
