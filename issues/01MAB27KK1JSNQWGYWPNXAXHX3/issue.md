---
title: "Remove the retired Paca warm pool from the Vole runner executor"
state: closed
author: keenan
created: 2026-12-21T01:07:38Z
labels:
  - ci
assignees:
  - keenan
---
Paca removed warm pooling entirely in dd36825; macOS uses explicit snapshot restore and the paca create --pool/--pool-target flags and paca pool commands no longer exist. Vole still passes --pool/--pool-target by default for non-Linux guests, keeps PACA_POOL/PACA_POOL_TARGET, copies shares in and out for pooled slots, and documents/tests the old workflow.

Work:
- Remove warm-pool flags and environment variables from ci/execute/paca, always attach shares live with --share, and stop copying shares in/out (the job tree remains copy-in/copy-out).
- Remove pool-specific branches from tests and fake Paca fixtures.
- Update docs/runner.md and command help that describe the macOS warm pool; describe current cold-boot behavior and, if useful, point to Paca snapshot restore as an explicit separate mechanism.
- Keep the change focused; Windows guest support is separate work.

Acceptance:
- Vole never calls paca with --pool or --pool-target and no longer reads PACA_POOL or PACA_POOL_TARGET.
- Shares are attached live for macOS, Linux, and Windows guests; only the job tree is copied in and out.
- Tests cover the live-share path and the fake-Paca scripts no longer special-case pool flags.
- Documentation and generated CLI help no longer mention the retired warm pool; vole workflow check and vole workflow run verify pass.
