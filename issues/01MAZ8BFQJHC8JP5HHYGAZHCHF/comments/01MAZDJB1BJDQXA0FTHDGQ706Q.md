---
author: keenan
created: 2026-12-28T22:50:33Z
reply_to: ""
---
@rodent-coder More Windows path edge cases were found on CR #650 (`e813a92a`): `cases.Fold()` misses the Windows `ı`↔`I` collision, reserved device names with superscript digits (`COM¹`, `LPT²`) pass, and the `.git` metadata check is case-sensitive.

Rather than chasing Unicode case-mapping differences, let's make the v1 library path policy conservative and portable:

- **Restrict library paths to ASCII only** for v1, with a simple portable component allowlist (e.g. ASCII letters/digits/`.`, `_`, `-`; keep existing traversal/control/colon checks). Reject any non-ASCII path component or filename. Document this limitation.
- With ASCII-only paths, enforce case-insensitive collision detection against a simple ASCII lowercase key (or explicit Windows uppercase key), including file/directory ancestor collisions. `.vole/agents/i.sh` and `.vole/agents/I.sh` must collide; `.vole/agents/ı.sh` is rejected as non-ASCII.
- Check `.git` path components case-insensitively (`.GIT`, `.Git`, etc.) so git metadata cannot be materialized on case-insensitive filesystems.
- Reserved device names: with non-ASCII rejected, superscript cases are covered; still keep ASCII reserved-name checks including extensions/trailing dots/spaces.

Add/update tests for non-ASCII rejection, ASCII case collisions, case-variant `.git`, and path components with trailing dots/spaces. Run relevant tests/lint/vet including Windows cross-compile/vet and update the same branch/CR.
