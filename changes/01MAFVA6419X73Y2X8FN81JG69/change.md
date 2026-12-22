---
title: "Allow rerunning runs that could not run"
state: open
author: keenan
base: main
head: 93d4f3b06a010ac689a9cdb5761a4f88e0a57ec6
head_ref: fix-rerun-error-runs
closes:
  - 01MAFV8YSN4K6B54M7DJB93ET9
created: 2026-12-22T21:42:55Z
---
Store.Requeue only accepted success, failed, and canceled runs. A run that stopped during setup is recorded as error, even though the run page and CLI already allow rerunning it, so the action failed with `only a finished run can be rerun`.

Include error among the finished statuses Requeue accepts, and cover a setup-failure run being requeued in the queue tests. Verified with `go test ./ci/runs ./server/ssh ./server/web` and `vole workflow check`.
