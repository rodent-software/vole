---
title: "Give a hand-run instance the file modes and socket directory Linux packaging provides"
state: merged
author: keenan
base: main
head: 8f24ae1f8c7873da346344c2686b02aac6df781b
head_ref: macos-defaults
closes:
  - 01M7ZVF0E8YXKD6A8TNX1MW8B3
created: 2026-11-21T20:14:54Z
merged_base: a4a6d1e9fadeb929dc7ace3728032e94eda1a7e2
merged_head: 8f24ae1f8c7873da346344c2686b02aac6df781b
merged_by: keenan
merged_at: 2026-11-21T20:30:27Z
---
Closes #350.

## Why

Three things a Vole forge gets from its Linux package are missing when it runs on a Mac, and all three fail quietly rather than loudly.

## Implementation

- `internal/secure.Restrict()` sets `umask 0027`, unix build tag plus a no-op elsewhere, called at the start of `serve` and `runner`. The systemd unit already does this; launchd has no equivalent, so a macOS forge would create SQLite, git, spool, and ACME files at the user's default 022. `data/` is 0700 so it was contained, but the defence was the unit's.
- `server.ensureFrontDoorDir` creates the front-door socket's directory (0750) when it is missing and the listener warns that the sshd account still needs access to it. Until now `ssh_listen = "socket"` on anything but a packaged host failed with `ENOENT`, because only tmpfiles.d and the post-install script made `/run/vole`. An existing directory is untouched — its group and setgid bit are the installer's decision.
- `cmd/vole/init.go` resolves symlinks on the config's directory before comparing paths. macOS puts `/var` behind `/private/var`, so `init` named one way and a later command named the other compared unequal and printed a `--config` hint it did not need. Resolving the directory rather than the file also works before the file exists.

## Verification

- New tests: the socket directory is created at 0750, a second call leaves it alone, and a file in its place is refused; a config reached through a symlinked directory and through its target compare equal.
- `vole workflow run verify` passes on this branch, including the macOS cross-build step.
- `GOOS=darwin go vet ./...` and a darwin build pass.
- The umask is not unit-tested: it is process-global, and a test that sets it would race every parallel test in the package. It is one `syscall.Umask` call, and the effect is covered by the packaging (a file created under `serve` is 0640).
