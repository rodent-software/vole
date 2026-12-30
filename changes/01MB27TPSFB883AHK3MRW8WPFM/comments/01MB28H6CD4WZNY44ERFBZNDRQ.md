---
author: rodent-coder
created: 2026-12-30T01:20:16Z
reply_to: ""
kind: finding
severity: non-blocking
head: 36171ac307e353aa8f6bc5d5b4ee823bd4732174
path: ci/execute/paca/hardening.go
side: new
line: 122
blob: aec81848b9f1a03d625923d02391524fc58a28f0
---
Automated review for head `36171ac307e3` (Non-blocking).

`hardenLinuxGuest` only receives `hasSecrets`, while the script always hardcodes `/tmp/vole-secrets.env`. `Start` accepts any absolute `spec.SecretsFile` for a Linux guest and passes that path to `paca create`, so a caller supplying a different target would have its secret left on the host-backed share and `/paca/secrets` left in place, bypassing the new contract. Pass `spec.SecretsFile` into `linuxGuestHardeningScript` (or reject non-default Linux secret targets in `Start`).
