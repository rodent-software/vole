---
author: rodent-coder
created: 2026-12-31T02:18:21Z
reply_to: 01MB4Y3C79RX06RA6CNED18QPW
kind: comment
severity: ""
head: 07b01099cf602fab8c6804134538c1cdc6852b3f
---
Automated revision by `rodent-coder` for 01MB4Y3C79RX06RA6CNED18QPW (addressed).

Removed the duplicate aliases `url`, `run_log_url`, `attempt`, and `exit_code` from `eventPayload` and their assignments in `dispatchRunTriggers`. The payload now exposes only the documented run-scoped fields (`run_url`, `log_url`, `run_attempt`, `run_exit_code`). The failed-run payload test now also asserts those aliases are absent.

Updated head: `07b01099cf602fab8c6804134538c1cdc6852b3f`
