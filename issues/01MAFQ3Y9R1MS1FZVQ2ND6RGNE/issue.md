---
title: "Add one-command runner-install.sh bootstrap for runner machines"
state: closed
author: keenan
created: 2026-12-22T20:29:36Z
assignees:
  - keenan
---
Make runner setup a single `runner-install.sh` bootstrap and use prebuilt Paca guest assets.

A new machine currently needs separate Vole/Paca package installs, a source checkout to build guest assets, an account, SSH key, host key pin, env file, and service setup. Add `packaging/runner-install.sh` published in the release and served from the channel (`/vole/channels/stable/runner-install.sh`) that:

- installs Vole and Paca from the release channel (or a pinned version);
- installs Linux guest assets through `paca assets install-linux` and the host packages (`virtiofsd` on Linux);
- creates the Linux runner account/home/key, adds KVM access, pins the forge host key, writes `/etc/vole/runner.env`, enables the service;
- supports macOS per-user LaunchAgent setup;
- is idempotent, has `--dry-run`, `--help`, and `--check` (doctor-style preflight/status checks);
- prints the public key and exact forge registration commands.

Update release packaging, install/deployment docs, and cloud-init/docs references to use the new script and prebuilt asset archive. No new `vole runner setup` CLI command is needed.
