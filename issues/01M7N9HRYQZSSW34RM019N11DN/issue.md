---
title: "P2: Package and deploy the sshd front door"
state: closed
author: keenan
created: 2026-11-17T17:40:50Z
labels:
  - deployment
  - p2
assignees:
  - keenan
---
Part of #302. Design: #268. Builds on #304 and #305.

The code is no good until a package installs it, and the parts of this that break on someone's first boot are all here.

## Work

- [ ] `packaging/scripts/postinstall.sh`: create the `git` account — primary group `git`, no home, shell `/usr/bin/vole ssh-shell`, not in the `vole` group — and add `vole` to `git` so it can create the socket in a `vole:git` directory.
- [ ] Refuse to take over an existing `git` account. A machine that already runs another forge has one, and a package that silently adopts it is how a front door locks out somebody's other forge. The drop-in is rendered with `ssh_user`, so the operator sees the name the instance actually uses.
- [ ] `packaging/systemd/vole.service`: `SupplementaryGroups=git` and `RuntimeDirectory=vole`; a `tmpfiles.d` entry for `/run/vole` at `2770 vole git`, because systemd cannot create a mixed-owner runtime directory on its own.
- [ ] No new capability: sshd owns port 22, so `CapabilityBoundingSet=` stays empty. Say that in the unit's comment where it currently explains how to get `CAP_NET_BIND_SERVICE` for 22.
- [ ] Ship the sshd drop-in as `/usr/share/vole/sshd/vole.conf` and do not install it. Enabling the front door is the operator's decision, taken in their own sshd.
- [ ] Render the drop-in from one Go template function so the `Match` block, `ssh_user`, the binary path (`os.Executable()`), and the config path cannot disagree with what `ssh-authorized-keys` prints. Cover it with a test; run `sshd -t` against the rendered file when `sshd` is on `PATH`, and skip cleanly when it is not (the CI container will not have it).
- [ ] `packaging/vole.toml` and `deploy/cloud-init/vole.yaml` gain the front-door block, commented out, and `deploy/cloud-init/runner.yaml` loses `:2222` in the front-door flavour.
- [ ] `scripts/check-deploy.py`: its assertion at line 211 pins `--remote ssh://git@${forge_host}:2222`. It has to learn that both shapes are correct, or the deployment file check fails on the file that made the change.

## Acceptance criteria

- A clean install with the front door off is byte-identical in behaviour to today: no `git` account, no sshd drop-in installed, no `/run/vole`, listener still on 2222.
- Enabling it is: copy the drop-in, `sshd -t`, reload sshd, set the two config fields, restart `vole`. The documented steps are the ones the packages support.
- A host with an existing `git` account is left alone, and the install says so.
- `sshd -t` accepts the shipped drop-in where sshd is available.
- `python3 scripts/check-deploy.py` passes, and so does the `packages` step of `verify` for both `.deb` and `.rpm`.

## Security notes

- The drop-in is the security surface: `AuthorizedKeysFile none`, `PasswordAuthentication no`, `KbdInteractiveAuthentication no`, `DisableForwarding yes`, `PermitTTY no`, `PermitUserRC no`. A test should assert every one of those lines is present, because a dropped one is silent.
- `ProtectSystem=strict` already covers `/var/lib/vole`, and `RestrictAddressFamilies` already includes `AF_UNIX`.
- Note the SELinux and AppArmor consequence in the packaging docs: sshd running a command as `vole` that execs a binary as `git` is a cross-domain exec that a hardened host may deny by default.
