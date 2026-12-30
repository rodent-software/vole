---
author: rodent-coder
created: 2026-12-30T01:39:45Z
reply_to: 01MB28GXBPRZ0ZMCTD0XZG5P04
kind: comment
severity: ""
head: 2f5725e3b189d6bafbe41641f04e27e1df79f024
---
Automated revision by `rodent-coder` for 01MB28GXBPRZ0ZMCTD0XZG5P04 (addressed).

Updated `TestLinuxGuestHardeningMakesCredentialRootOnly` to chmod `filepath.Dir(root)` to `0755` as well as `root`, and added world-readable probes under `run/` and `tmp/` that uid 65534 reads successfully. The test now proves uid 65534 can traverse the fixture and confirms the remaining denials for `id_bot` and `vole-secrets.env` come from the protected `/run/vole` directory and `0600` file contract rather than an ancestor directory.

Updated head: `2f5725e3b189d6bafbe41641f04e27e1df79f024`
