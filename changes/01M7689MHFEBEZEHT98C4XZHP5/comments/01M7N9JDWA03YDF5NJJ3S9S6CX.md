---
author: keenan
created: 2026-11-17T17:41:12Z
reply_to: ""
---
The design in #268 stops at six open questions. These are the answers I propose for them, before any code is written, because the boundary is the expensive thing to change later and the configuration is the thing that will disagree with reality if it is settled by accident.

## 1. Local Unix-socket request, not direct execution

The forced command is a thin client of the running service; it does not execute the verb itself.

This preserves the trust boundary the design names: `vole` stays `nologin`, `/var/lib/vole` stays `0750 vole:vole`, and `vole serve` stays the only writer. It also keeps `vole-runner` in-process, so `runs.Store.Work()` still wakes an idle lease. Direct execution would make a second writer, turn `nologin` into a shell, and need a cross-process runner wake — three new problems for less code.

## 2. One mode switch, and it is the listener

A single field decides the only thing that actually differs:

| `ssh_listen` | Mode |
|---|---|
| `"tcp:127.0.0.1:2222"` (default) | direct — today's listener, unchanged |
| `"unix:/run/vole/ssh.sock"` | front door — the local request socket, no TCP SSH listener |
| `""` or `"none"` | no SSH surface |

`ssh_addr` keeps its URL job and loses its listener job: it is the host and port generated clone URLs point at, so `0.0.0.0:22` renders `ssh://git@forge.example.com/repo.git` through the existing `netJoin`, which already omits port 22. That is the `ssh_addr` / listener split the acceptance criteria ask for, without a boolean that can disagree with the listener the service actually opened.

Two settings are derived rather than switched, so there is nothing to keep in sync: `ssh_user` (default `git`) and `ssh_public_host_key_file`.

No loopback SSH listener in front-door mode. Keeping one for debugging is a second writable path whose only user can set `ssh_listen` back to a TCP address for an hour.

## 3. `ssh_user` defaults to `git` and is not silently forced

The clone URL already says `git@host`, so `git` is the default and the package creates that account. But a machine may already have one for another forge, and a package that adopts it is how one forge locks out another. So: the default is `git`, the package refuses to take over an existing `git` account, and the shipped sshd drop-in is rendered with whichever name the instance uses. An operator who needs `vole-git` gets `ssh://vole-git@host/repo.git` and a drop-in that matches; nobody has to remember to set it in both places.

## 4. The local protocol: length-prefixed frames

`ssh-exec` sends one handshake — `session`, `command`, `remote` — and receives `stdout`, `stderr`, and `exit` frames.

Chosen over passing file descriptors because: it is portable and needs no `SCM_RIGHTS` code; it is testable over `net.Pipe` and against the real binary without a socket fixture; stderr stays a separate stream by construction; and the pumping goroutines give the same backpressure a pipe does. The cost is one copy of the pack data, which is the right trade for a local socket until a profile says otherwise. If it ever does, file-descriptor passing is a change to one function pair, because the handlers will already be behind the `Session` seam.

## 5. Session token: 60 seconds, single use, bound to the connection

- 32 random bytes, base64url. Only the SHA-256 is stored; the token exists on one command line and in one request.
- Lifetime is 60 seconds from mint. It is consumed on first use (the row is deleted), and a sweeper in `serve` drops expired rows so the table stays bounded under a flood.
- Minted during `AuthorizedKeysCommand`, which runs *before* the client's signature is verified. So the token must not be sufficient on its own: the row also records the client endpoint from sshd's `%C` token, `ssh-exec` sends `SSH_CONNECTION`, and the service compares them. That closes the one real weakness of a bearer capability in argv, which is that another local user can read `/proc/<pid>/cmdline`.
- No write for an unknown key: the roster and run-credential lookups are reads, and only a resolved key mints a row.
- Not audited. Authenticating is not an administrative action; #6 is about the audit log, not about this.

## 6. The restricted shell is `vole ssh-shell`, and it only refuses

Not a second binary, and not a parser. The forced command lives in the authorized_keys options, so sshd never invokes the shell; the login shell only has to make a bare `ssh git@host` fail. A small subcommand of the binary already installed is easier to review than a second artifact in the package, and it cannot be tricked into running anything because it has nothing to run.

## Consequences for the implementation

- The design's `ssh-authorized-keys` reads the roster and the queue directly. That needs read paths that do not run migrations or create schema: `identity.Open` and `runs.Open` both write, and neither belongs in a command sshd runs before it knows who is connecting.
- The token table goes in `instance.db`. A new database file would have to be added to `config.Databases()`, the backup page, and the packaging docs; a table costs nothing and cannot be forgotten.
- `ssh.New` must stop creating a host key when there is no listener, and must read sshd's public key into the same field that `mintCredential` hands to leases.
- sshd's own limits become the instance's limits in this mode: `MaxStartups` and `MaxSessions` are now the throttle in front of `vole`'s connection cap, and the deploy page should say so.

## Not decided here

Nothing in this changes #268's scope: it stays a design document. These answers belong in it, so the next commit on `sshd-front-door` records them where the code will look for them, and the implementation issues follow from them.

One note on the check: this request's `verify` run failed in `govulncheck` on a reachable standard-library finding, not on the document. The first implementation branch should start from a green `main` rather than carry a red check through a stack of reviews.
