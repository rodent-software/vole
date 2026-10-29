---
author: keenan
created: 2026-10-29T21:18:07Z
reply_to: ""
---
Implemented on `ci-records-in-db`, opened as #83.

`data/runs.db` is now the durable store for finished attempts (`run_attempts`, `run_steps`, `run_attempt_artifacts`). The runner sends the record with `finish`; the server validates it against the lease and the job, checks the log and artifact pointers, and stores the attempt and the run status in one transaction. The runner no longer pushes a record commit. A tagged build still pushes its release pointers after the record is stored.

Pre-receive refuses new `runs/` files. `vole admin index rebuild` imports records still on an old branch, idempotently, and keeps `runs.db` as the source going forward. Server and runners must be upgraded together; an old runner finish carries no record and is refused.

Existing `runs/` commits remain in history. Erasing them would require rewriting the protected `vole` branch and every clone, which this change deliberately does not do; it stops new records and imports the old ones.
