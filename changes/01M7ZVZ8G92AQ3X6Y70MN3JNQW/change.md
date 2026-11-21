---
title: "Render the sshd front door for the platform it runs on"
state: open
author: keenan
base: main
head: 11c34531d7be8420d174fe6b625ff0bc31defcf5
head_ref: macos-sshd-render
closes:
  - 01M7ZVF5NWM5S9SV5AD00KFGC7
created: 2026-11-21T20:15:11Z
---
Closes #351.

## Why

The drop-in was Linux-only prose. The Match block itself works on macOS, but every operation around it is different: there is no `/etc/ssh/sshd_config.d` on macOS, reloading sshd is `launchctl`, accounts come from `sysadminctl`, the shell wrapper is wherever the install put it, and Vole and its config are wherever the install put those. The only copy that existed was rendered at build time from one fixed set of Linux paths.

## Implementation

- `sshdconfig.Options` now carries `Platform`, `Destination` (the path the `Include` line names), `ServiceUser` (the account sshd runs `AuthorizedKeysCommand` as), `Shell`, and `Socket`. `defaultsFor(platform)` gives the Linux packaged paths or the macOS equivalents, and empty fields fall back to them, so `PackageDefaults()` keeps its meaning.
- `Render` branches on platform for the numbered steps only — Remote Login, `launchctl kickstart -k system/com.openssh.sshd`, `brew services restart`, and `sysadminctl` instead of `systemctl` and `useradd`. The Match block is shared, and `AuthorizedKeysCommandUser` now comes from the options instead of a literal.
- `vole ssh-config` renders the file for this machine and this instance: the running binary (`os.Executable`), the resolved config, the configured `ssh_user`, and `runtime.GOOS` by default, with `--platform`, `--destination`, `--user`, `--service-user`, `--vole`, and `--ssh-shell` to override. It installs nothing.
- A macOS render replaces the shared `/run/vole/ssh.sock` default with a macOS path: `/run` does not exist there, and nobody chose that value. A socket the operator did set is printed verbatim.
- `packaging/sshd/vole.conf` and `docs/cli.md` regenerated; `docs/deploy/index.md` gains the macOS steps, including that `ssh_socket` must name a directory both accounts can reach.

## Verification

- New renderer test: the macOS render names `launchctl`, `systemsetup -setremotelogin on`, `brew services`, and `sysadminctl`, and contains neither `systemctl` nor `useradd`; the Include line and `ssh_socket` come from the options.
- New command tests: `--platform darwin` renders the instance's `ssh_user` and socket, `--platform linux` reproduces the shipped file, an unknown platform is refused, and a config with the Linux socket default gets a macOS suggestion.
- The existing `sshd -T` test still accepts the Linux render, and the shipped file still matches `Render(PackageDefaults())`.
- `vole workflow run verify` passes on this branch, including the macOS cross-build step.
- Not verified on a Mac: CI runs Linux, so macOS `sshd -T` against the darwin render is #354's job. The text is checked; the acceptance by Apple's sshd is not.
