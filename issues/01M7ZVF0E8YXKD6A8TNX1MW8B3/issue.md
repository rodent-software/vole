---
title: "A macOS forge needs Linux-free defaults: umask, socket directory, path identity"
state: closed
author: keenan
created: 2026-11-21T20:06:18Z
labels:
  - deployment
assignees:
  - keenan
---
A Vole forge runs on macOS today from a checkout, but three things it gets from a Linux package it does not get from the platform:

- **No umask.** `packaging/systemd/vole.service` sets `UMask=0027`; launchd has no equivalent, so a macOS `vole serve` creates SQLite, spool, and ACME files at the user's default 022. `data/` is 0700 via `internal/secure`, so it is contained, but the defence comes from systemd today and would be missing.
- **`/run/vole` does not exist.** `ssh_socket` defaults to `/run/vole/ssh.sock`, and `serve` with `ssh_listen = "socket"` fails because the directory is only created by `packaging/systemd/vole.tmpfiles` and `packaging/scripts/postinstall.sh`.
- **`/private/var` is a symlink.** `cmd/vole/init.go`'s `samePath` uses `filepath.Abs`, so a config named through `/var/...` and through `/private/var/...` compares unequal and init prints `--config` hints it does not need. The same applies to any symlinked data directory.

Scope:

- [ ] `internal/secure`: a `Restrict()` umask helper with a unix implementation and a no-op elsewhere, called at the start of `serve` and `runner`. A packaged Linux install already has it; setting it where the unit did is harmless.
- [ ] `server`: when the front-door socket's directory is missing, create it (0750) and log a warning naming the account that still needs access, instead of failing with `ENOENT`. An existing directory, such as the packaged `vole:git 2770`, is left exactly as it is.
- [ ] `cmd/vole/init.go`: resolve symlinks on the directory before comparing config paths, so `/var` and `/private/var` are one path.
- [ ] Tests for the socket-directory case and the symlinked path.

Acceptance criteria:

- `vole serve` with `ssh_listen = "socket"` and a socket path under a missing directory starts, creates the directory, and warns.
- Files created by `serve` and `runner` are group-readable at most (0640/0750).
- `vole admin init --dir /var/tmp/x` and the same directory reached through `/private/var/tmp/x` print the same next steps.
- `go test ./...` passes on Linux, and `GOOS=darwin go vet ./...` still does.
