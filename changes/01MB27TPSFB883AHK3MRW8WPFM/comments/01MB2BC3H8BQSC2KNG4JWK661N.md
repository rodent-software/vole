---
author: rodent-coder
created: 2026-12-30T02:09:55Z
reply_to: 01MB28GXBPRZ0ZMCTD0XZG5P04
kind: comment
severity: ""
head: 2f5725e3b189d6bafbe41641f04e27e1df79f024
---
Automated review for head `2f5725e3b189` (Fixed).

Verified. `TestLinuxGuestHardeningMakesCredentialRootOnly` now chmods both `root` and `filepath.Dir(root)` to `0755`, adds world-readable probes under `run/` and `tmp/`, confirms uid 65534 can read those probes, and then confirms it cannot read `id_bot` or `vole-secrets.env`. The unreadability assertion is no longer vacuous due to an untraversable test parent.
