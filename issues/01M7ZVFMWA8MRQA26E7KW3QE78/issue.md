---
title: "Put the system sshd in front of Vole on macOS"
state: closed
author: keenan
created: 2026-11-21T20:06:39Z
labels:
  - deployment
assignees:
  - keenan
---
PORT 22 on a Mac is a decision and a set of instructions, not code: the Match block works, but the paths and the tooling around it are all different. Today `internal/sshdconfig` hardcodes `useradd`, `systemctl`, `/usr/lib/vole/ssh-shell`, and `/usr/bin/vole`, and there is no CLI to render the drop-in with an instance's real values.

Scope:

- [ ] Use `vole ssh-config --platform darwin` (from the renderer issue) to produce the drop-in.
- [ ] Document the macOS steps end to end: enable Remote Login (`systemsetup -setremotelogin on`), append `Include /etc/ssh/vole.conf` to `/etc/ssh/sshd_config`, `sudo sshd -t`, `sudo launchctl kickstart -k system/com.openssh.sshd`, create the forced-command account with `sysadminctl` or `dscl` and the wrapper as its shell, choose `ssh_socket` somewhere both accounts can reach, and restart `vole serve`.
- [ ] Decide how the socket directory gets its group on macOS: a `vole` + `git` group pair created by the service install, or a single shared group, and what the socket's 0660 means for each.
- [ ] A test that the darwin render is accepted by macOS `sshd -t` (run on a Mac; the Linux job can only check the Linux render).
- [ ] Update `docs/deploy/index.md` and the front-door reference so the Linux and macOS procedures sit side by side.

Acceptance criteria:

- On a Mac, clone over port 22 with no port in the URL, using an account whose shell is the Vole wrapper, following only the docs.
- The rendered file names the running binary, the real config, and the configured `ssh_user`.
- `sshd -T` accepts it on that machine.
