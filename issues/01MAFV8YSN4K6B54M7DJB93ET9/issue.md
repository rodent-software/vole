---
title: "Allow rerunning runs that could not run (status error)"
state: closed
author: keenan
created: 2026-12-22T21:42:15Z
labels:
  - bug
  - ci
assignees:
  - keenan
---
Clicking **Rerun** on a finished run whose status is `error` (could not run, for example because image setup failed) fails with `only a finished run can be rerun`.

The run page enables Rerun for every status except `queued` and `running`, and the SSH rerun verb has the same rule. However `Store.Requeue` only accepts `success`, `failed`, and `canceled` rows. A run that never started is recorded as `error`, so the UI offers the action and the store refuses it.

Expected: rerunning an `error` run queues the same pinned job again, just like other finished runs, and the CLI and browser agree.

Example: https://rodent.software/vole/runs/01MAFRW5APH82XYDBEHT9M3X37 (status `error`, setup failed).
