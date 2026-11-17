---
author: keenan
created: 2026-11-17T22:17:51Z
reply_to: ""
---
As built, this document is now historical rather than proposed.

The front door is five changes under #302: #308 (the session seam), #309 (tokens and the three internal commands), #310 (`ssh_listen` and the local listener), #311 (packaging), and #312 (documentation, open). What follows are the places where the implementation differs from this document, so that whoever lands it can correct the text rather than inherit it.

**Configuration is one mode plus one path.** `ssh_listen = "tcp" | "socket" | "none"`, with `ssh_socket` holding the Unix socket path. This document proposed an address with a scheme (`unix:/run/vole/ssh.sock`), which would have duplicated the path `vole ssh-exec` already has to read. `ssh_addr` keeps its URL role and loses its listener role in `socket` mode; validation refuses another port there, because a clone URL carrying 2222 is exactly what the mode exists to remove.

**The restricted shell is not a refusal-only shell.** This document said the `git` account's login shell "allows only `/usr/bin/vole ssh-exec …` and refuses an interactive session". sshd runs a forced command *through the login shell with `-c`*, so the shell is on the path of every command. `vole ssh-shell` accepts one shape — the line `ssh-authorized-keys` printed — and `exec`s it, refusing everything else including an interactive session. Because of that, `ssh-authorized-keys` refuses a config path containing whitespace instead of generating shell quoting.

**The session token is bound to the connection.** 60 seconds, single use, SHA-256 at rest, and the row records the client endpoint from sshd's `%C`, which `ssh-exec` asserts against `SSH_CONNECTION`. That closes the argv-visibility problem this document raised. It also means the sshd drop-in must pass `%C`; it does.

**The host key is required, not optional.** In `socket` mode a missing or unreadable `ssh_public_host_key_file` fails startup, and `ssh.New` no longer creates a private host key it would never present.

**The package installs the account and ships the sshd configuration.** No loopback listener in this mode, as this document argued; no new capability either, since sshd owns 22. The drop-in must be included *last* in `sshd_config`, because a `Match` block applies to everything after it — the reason the package ships the file instead of installing it.

The operational steps, the migration, and the rollback are in #312, which adds **Put sshd in front of Vole** to `docs/deploy/index.md`. Once that lands, the only edit this document needs is its status line and a link to that section.
