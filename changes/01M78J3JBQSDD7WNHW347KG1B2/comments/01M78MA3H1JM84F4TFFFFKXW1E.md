---
author: keenan
created: 2026-11-12T19:38:46Z
reply_to: ""
---
Rebased onto `7c02af1` (the Go 1.27.4 toolchain).

- Kept `docs/getting-started.md` deleted; it is replaced by `install.md` and `quickstart.md`.
- The verify image auto-merged to the 1.27.4 base while keeping `python3-venv` for the docs step.
- Updated `docs/install.md` from Go 1.27.3 to 1.27.4 to match the new toolchain pin.

New head: `1f8afe73515d58c14774878f30f33bfe318d0c3b`.

`./vole workflow run verify` now passes end to end on this head, including the docs build and `govulncheck`. The pushed branch's CI run is queued.
