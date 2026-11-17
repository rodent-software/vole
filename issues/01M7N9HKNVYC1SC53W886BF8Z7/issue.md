---
title: "P2: vole serve owns the front door: ssh_listen, the local request socket, and sshd's host key"
state: closed
author: keenan
created: 2026-11-17T17:40:45Z
labels:
  - deployment
  - p2
  - security
assignees:
  - keenan
---
Part of #302. Design: #268. Decisions: the comment on #268. Builds on #303 and #304.

This is where the mode becomes real: `vole serve` stops being only an SSH server and becomes the thing a forced command talks to.

## Configuration

One switch, not two. `ssh_listen` decides what the service binds:

| `ssh_listen` | Mode |
|---|---|
| `"tcp:127.0.0.1:2222"` (default) | direct: today's listener, unchanged |
| `"unix:/run/vole/ssh.sock"` | front door: the local request socket, no TCP SSH listener |
| `""` or `"none"` | no SSH surface |

`ssh_addr` keeps its URL job and loses its listener job: it is the host and port generated clone URLs point at, so `0.0.0.0:22` renders `ssh://git@forge.example.com/repo.git` because `netJoin` already drops port 22.

Two settings only matter in front-door mode, and are derived rather than switched:

- `ssh_user` (default `git`) is the account in generated clone URLs and in the sshd `Match` block.
- `ssh_public_host_key_file` (e.g. `/etc/ssh/ssh_host_ed25519_key.pub`) is the key runners and bot credentials verify. A missing or unreadable file fails startup in front-door mode rather than handing a job a key that cannot verify the host.

## Work

- [ ] `server/ssh`: `ServeLocal(ln)`, an accept loop for framed requests. It reuses `conns`, `handlers`, `track`, and `Close`, so the connection cap, the shutdown wait, and "a closed server has no handler writing into the data directory" all still hold.
- [ ] Consume a token, compare the client endpoint, then call the same `exec` the built-in server calls — with the account and credential fingerprint from the row, not from the request.
- [ ] `server/server.go:289`: build the listener from `ssh_listen`; log which mode is active; remove the socket file on close.
- [ ] A sweeper in `serve` drops expired token rows (the store's `Prune`), so the table is bounded even if sshd is hammered.
- [ ] `forge/config`: `SSHListen`, `SSHUser`, `SSHPublicHostKeyFile`; validation in `forge/config/validate.go` — front-door mode requires a port-22 (or portless) `ssh_addr`, a readable public host key, and an account name that is not `vole`.
- [ ] `ssh.New`: do not create a host key when there is no listener. In front-door mode read and parse sshd's public key into the same `hostKey` field, so `mintCredential` and the lease `host_key` carry sshd's key with no job-side change.
- [ ] `server/web/codebrowser.go:443`: `ssh://<ssh_user>@…` instead of a hardcoded `git@`.

## Acceptance criteria

- With `ssh_listen = "unix:/run/vole/ssh.sock"`, the service opens no TCP SSH listener and the socket is created at mode `0660` in a `vole:git` directory.
- The same verbs return the same bytes and the same exit status over `Serve` and `ServeLocal` — one table-driven equivalence test covering `git-upload-pack`, `git-receive-pack`, `vole-whoami`, `vole-admin`, `vole-secret`, `vole-run-*`, `vole-channel`, `git-lfs-transfer`, and `vole-runner`.
- A front-door instance whose `ssh_public_host_key_file` is missing refuses to start, with a message naming the file.
- A lease minted in front-door mode carries sshd's public key, and a job that pushes with it verifies the host.
- Direct mode is unaffected, including the handshake timeout, connection cap, and git-process cap.
- `vole whoami` and the clone menu print the configured `ssh_user`. No port appears when `ssh_addr` is port 22.

## Test note

`ServeLocal` gets its own harness beside `server/ssh/sshserver_test.go`, driven by a small framed client (which is also what makes the protocol testable without a subprocess). The runner path is the one to watch: a lease that parks on `runs.Store.Work()` must still wake, which is precisely why the verb stays in this process.
