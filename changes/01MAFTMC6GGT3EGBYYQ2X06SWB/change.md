---
title: "Automate SSH setup on port 22 by default"
state: merged
author: keenan
base: main
head: 8bccde610b0239b83c2b03078e01f4bffeaeeacd
head_ref: auto-ssh-port-22
created: 2026-12-22T21:31:00Z
merged_base: 93d4f3b06a010ac689a9cdb5761a4f88e0a57ec6
merged_head: 9ac6b979c0caab3729415f6178b3bda9d14bc6dc
merged_by: keenan
merged_at: 2026-12-22T22:16:25Z
---
Fresh installs currently need several manual steps to put SSH on port 22. This adds a packaged ssh_listen = "auto" mode resolved before vole.service starts by vole-ssh-setup.service: use the system sshd front door on 22 when available, bind Vole directly to 22 if sshd is absent and the port is free, otherwise fall back to 2222.

The resolved mode is written to /run/vole/ssh-auto.toml and re-evaluated on each boot; vole.toml is not rewritten, and an explicit ssh_listen or ssh_addr is left alone. Cloud-init now defaults SSH_PORT to 22, and the package grants CAP_NET_BIND_SERVICE for direct binding on 22/80/443.

On Windows, where there is no boot helper and Microsoft's OpenSSH lacks the AuthorizedKeysCommand hooks the front door needs, vole serve resolves ssh_listen = "auto" at startup to Vole's own direct listener: port 22 when free, otherwise 2222 (for example when Windows OpenSSH already owns 22). It does not edit OpenSSH or write an overlay; explicit ssh_listen or ssh_addr still wins. The generated Windows config now defaults to auto and the docs/installer messages describe the 22-or-2222 choice.

Verification: go test ./... on Linux (CR run), targeted forge/config, cmd/vole, and internal/sshsetup tests on Windows, windows/linux/darwin cross-builds, go vet ./..., scripts/check-deploy.py, scripts/check-links.py, and vole workflow check. The full vole workflow run verify was not run locally because Paca/guest assets were not used here.
