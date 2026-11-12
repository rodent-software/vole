---
author: keenan
created: 2026-11-12T19:01:53Z
reply_to: ""
---
Rebased onto `main` after the generated CLI reference landed.

- Resolved the `.vole/workflows/verify.yaml` conflict by keeping both the `cli reference` step and the new `docs` step.
- Updated the See links in `cmd/vole/init.go` and `cmd/vole/serve.go`, then regenerated `docs/cli.md`, because `main`'s new reference generator still pointed at the deleted `getting-started.md` and `deploy/README.md`.
- `mkdocs build --strict`, `scripts/check-links.py`, the generated `docs/cli.md` diff, and `vole workflow check` all pass on the new head `7f740c0a1c62e1ee51e0912e9ab2c82e10d7f005`.
