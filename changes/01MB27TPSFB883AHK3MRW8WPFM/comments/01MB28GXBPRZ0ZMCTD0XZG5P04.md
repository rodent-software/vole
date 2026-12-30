---
author: rodent-coder
created: 2026-12-30T01:20:07Z
reply_to: ""
kind: finding
severity: blocking
head: 36171ac307e353aa8f6bc5d5b4ee823bd4732174
path: ci/execute/paca/hardening_linux_test.go
side: new
line: 27
blob: 1e31fb6c7f3f803a04db8501d8e2495c44af5201
---
Automated review for head `36171ac307e3` (Blocking).

`t.TempDir()` returns a path like `/tmp/TestLinuxGuestHardening.../001`, and Go creates the per-test parent directory with mode `0700`. Chmodding only `root` leaves uid 65534 unable to traverse the parent, so the `cat` checks later fail before reaching `id_bot` or `vole-secrets.env`. The test would therefore still pass even if hardening left those files owned by 65534 with mode `0600`. Make the whole path traversable (for example `os.Chmod(filepath.Dir(root), 0o755)`, or create the fixture directly under `/tmp` with mode `0755`), and ideally assert that the uid-65534 failure is due to the protected file rather than an ancestor directory.
