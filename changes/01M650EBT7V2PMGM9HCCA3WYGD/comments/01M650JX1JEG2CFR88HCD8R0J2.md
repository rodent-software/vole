---
author: keenan
created: 2026-10-29T23:40:37Z
reply_to: ""
---
Rebased onto `main` after #83 landed; the request is now clean against `main` at `5ece70a`. The migration note still applies: this build assumes `run_logs` is the new `(run_id, attempt, size, created, updated)` table and that logs are files under `data/logs/`. There is no compatibility path for LFS logs.
