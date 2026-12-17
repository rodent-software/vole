---
title: "Document Windows CI runners and unattended setup"
state: merged
author: keenan
base: main
head: c30266ec962f2222745b08c77301f886c58e9100
head_ref: fix/windows-runner-docs
closes:
  - 01MA0NQKZBXH2ZMJMXHZ51YNAV
created: 2026-12-17T00:23:25Z
merged_base: e7ed00a436e836d8b4d2600b8e18b1fd9fa224c5
merged_head: 7f4c5fc55a2b83bee80cf4f8c9cec2b9f2ddead7
merged_by: keenan
merged_at: 2026-12-17T00:34:23Z
---
Closes #484.

The Windows package ships `vole.exe`, which already contains `vole runner`, but
`docs/install.md` and `docs/deploy/windows.md` said Windows was not a runner and
that the package did not include the runner. There was also no Windows runner
setup procedure and no unattended way to keep one running, so the only working
setup was a hand-written logon wrapper that died with the interactive session.

Changes:
- `docs/deploy/windows.md`: remove the "Windows is a server and client, not a
  runner" warning and the "not a Paca host yet" claim; add a `CI runners on
  Windows` section covering the Hyper-V/Paca Linux HCS prerequisites, the
  `vole runner --guest linux/amd64` invocation, and that only `linux/amd64` jobs
  are offered. Add `Keep the runner running`, which explains that `vole service`
  only manages `serve` and gives a Scheduled Task recipe that starts the runner
  at boot under a dedicated account. Also stop saying the Windows package does
  not include the runner, and stop telling readers a separate Linux host must run
  CI.
- `docs/install.md`: state that the Windows package installs the forge server but
  not Paca or a configured runner, and point Windows users at the Windows runner
  section instead of saying runners must be Linux.
- `docs/runner.md`: add the Windows host prerequisite and link to the Windows
  setup section.

This depends on the Windows HCS guest support in the open change for #482
landing first; it is documentation-only and does not change code.

Verification: `vole workflow check` passes. MkDocs and `scripts/check-links.py`
could not run on this Windows host because Python is not installed; the new
relative links point at existing files and the default MkDocs heading anchors
`#ci-runners-on-windows` and `#keep-the-runner-running`. CI verify will run the
strict docs build and link check.
