---
author: rodent-coder
created: 2026-12-30T01:20:25Z
reply_to: ""
kind: finding
severity: non-blocking
head: 36171ac307e353aa8f6bc5d5b4ee823bd4732174
path: ci/execute/paca/hardening.go
side: new
line: 50
blob: aec81848b9f1a03d625923d02391524fc58a28f0
---
Automated review for head `36171ac307e3` (Non-blocking).

`secretsNew` is built with `$$` and then passed through `shellQuote`, which single-quotes it, so the shell receives the literal path `/tmp/.vole-secrets.$$` rather than expanding the PID. That makes the temp name fixed and predictable in world-writable `/tmp`. Although `rm -f` removes a pre-existing entry, an unprivileged process in the guest could race between the remove and the redirection to create a symlink or file there. Create the temp file under a root-only directory (for example `/run/vole` after securing it) or expand the PID before quoting and use an exclusive creation path.
