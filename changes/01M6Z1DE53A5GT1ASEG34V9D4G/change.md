---
title: "Name the configured host in the SSH clone link"
state: merged
author: keenan
base: main
head: 268b93688db5dd045cf92f61dc0922919b074fc6
head_ref: fix-ssh-clone-host
closes:
  - 01M6YTKZR50TDKSMWYQST22H95
created: 2026-11-09T02:15:22Z
merged_base: 2c988ecd4db8efc6be34ab06b0ada219e20612e4
merged_head: 268b93688db5dd045cf92f61dc0922919b074fc6
merged_by: keenan
merged_at: 2026-11-09T04:24:12Z
---
The clone menu built its SSH URL from `ssh_addr`, which is the address the
listener binds. On an instance listening on `0.0.0.0:2222` that offered
`ssh://git@0.0.0.0:2222/<repo>.git` — an address nobody can connect to — even
with `public_url` naming the instance.

## What changed

- `sshURL` is now a method on `Web` and takes the host from `public_url`, the
  configured name, keeping the port from `ssh_addr`, because that is the port the
  SSH server actually answers on. Without a `public_url` there is no configured
  name, so the listener address is still what it shows.
- The instance repository panel read the same helper, so both places agree.
- `netJoin` now brackets an IPv6 host and uses `net.JoinHostPort`, so
  `[::1]:2222` round-trips instead of becoming `::1:2222`.
- `docs/configuration.md` says where the SSH clone host comes from, next to the
  existing explanation of `public_url` for the HTTPS link.

## Result

With `ssh_addr = "0.0.0.0:2222"` and `public_url = "https://rodent.software"`, the
clone menu shows `git clone ssh://git@rodent.software:2222/vole.git`.

## Verification

- `TestSSHURLUsesTheConfiguredHost` covers a wildcard bind with a configured
  name, the default port being omitted, no `public_url`, and an IPv6 listener.
- `./vole workflow run verify` passes.

Closes #235.
