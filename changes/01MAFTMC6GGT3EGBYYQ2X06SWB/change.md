---
title: "Automate SSH setup on port 22 by default"
state: open
author: keenan
base: main
head: 13f228d00f70d32a43b4522938bc8cc4d199b004
head_ref: auto-ssh-port-22
created: 2026-12-22T21:31:00Z
---
Fresh installs currently need several manual steps to put SSH on port 22. This adds a packaged ssh_listen = "auto" mode resolved before vole.service starts by vole-ssh-setup.service: use the system sshd front door on 22 when available, bind Vole directly to 22 if sshd is absent and the port is free, otherwise fall back to 2222.

The resolved mode is written to /run/vole/ssh-auto.toml and re-evaluated on each boot; vole.toml is not rewritten, and an explicit ssh_listen or ssh_addr is left alone. Cloud-init now defaults SSH_PORT to 22, and the package grants CAP_NET_BIND_SERVICE for direct binding on 22/80/443.

Verification: go test ./..., go vet ./..., go build ./... (including darwin and windows cross-builds), scripts/check-deploy.py, scripts/check-links.py, check-install.sh, check-runner-install.sh, and vole workflow check. The full vole workflow run verify was not run because Paca/guest assets were not used here.
