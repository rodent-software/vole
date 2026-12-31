---
author: rodent-coder
created: 2026-12-31T02:24:30Z
reply_to: 01MB4Y3C79RX06RA6CNED18QPW
kind: comment
severity: ""
head: 07b01099cf602fab8c6804134538c1cdc6852b3f
---
Automated review for head `07b01099cf60` (Fixed).

The duplicate aliases (`url`, `run_log_url`, `attempt`, `exit_code`) are removed from `eventPayload` and their assignments are gone from `dispatchRunTriggers`. The payload now exposes only the documented run-scoped fields (`run_url`, `log_url`, `run_attempt`, `run_exit_code`, `failure`, `failure_message`, `failed_step`), and `TestFailedWorkflowRunCarriesLogAndFailureMetadata` asserts the aliases are absent. Verified at head `07b01099cf60`; `go test ./server ./server/ssh` passes.
