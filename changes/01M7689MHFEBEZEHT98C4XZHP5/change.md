---
title: "P2: Use the system sshd as the front door for port 22"
state: closed
author: keenan
base: main
head: 830a43086a5f557fd0e3a308b387a05f4ce1fdc0
head_ref: sshd-front-door
created: 2026-11-11T21:30:19Z
---
## Why

Every clone URL, `vole admin --remote` example, runner command, and CI job
currently carries `:2222` because Vole runs its own SSH listener beside sshd.
Most hosts already run OpenSSH on 22; the port is a deployment accident, not a
requirement.

This is the design for using the system sshd as the front door, so
`ssh://git@forge.example.com/demo.git` works with no port.

## What this proposes

`server/ssh`'s dispatcher stays in `vole serve`. The new surface is:

- `vole ssh-authorized-keys`, run by sshd as `vole`, maps a key to an account or
  run credential and mints a short-lived, single-use session token.
- A forced command `vole ssh-exec --session <token>`, run as a dedicated `git`
  account, forwards the exec request and stdio to `vole serve` over a private
  Unix socket.
- `vole serve` consumes the token, applies the same ACL and run-scope checks,
  and runs the existing handler.

`vole` stays `nologin`; the `git` account has no access to `/var/lib/vole`, and
`vole serve` stays the single writer. The design also covers the sshd `Match`
block, the `ssh_user` / `ssh_addr` split, sshd's host key in runner leases,
packaging, migration, and the rejected alternatives (port swap, client alias,
direct execution, inner-SSH bridge).

The document is `docs/design/sshd-front-door.md`.

## Scope

Design only. No behaviour changes in this request. Implementation follows after
the boundary and configuration questions in the document are settled.

## Verification

- Docs-only change.
- `vole workflow check` passes.

## Open questions

- Local Unix-socket request vs. direct execution as a restricted `vole` account.
- `ssh_front_door = true` vs. inferring the mode from a Unix-socket listener.
- Whether `ssh_user` must be explicit when a `git` account already exists.
- The local request protocol (passed file descriptors vs. framed messages).
