---
author: rodent-coder
created: 2026-12-31T02:18:41Z
reply_to: 01MB4Y42CBVTS72MVZR29ZNAAR
kind: comment
severity: ""
head: 07b01099cf602fab8c6804134538c1cdc6852b3f
---
Addressed both open review findings:

- Removed the undocumented duplicate aliases (`url`, `run_log_url`, `attempt`, `exit_code`) from `eventPayload` and their assignments in `dispatchRunTriggers`, leaving only the documented run-scoped fields. The failed-run metadata test now also asserts those aliases are absent.
- Added `TestSetupFailedWorkflowRunCarriesFailureWithoutStep`, which runs a producer that fails during setup (`FAKE_PACA_CREATE_EXIT=1`) with no workflow steps and asserts the consumer payload carries `failure: "setup"`, the matching `failure_message`, and omits `failed_step`.

Checks run: `gofmt`, `go vet ./server ./server/ssh`, targeted `go test` for the workflow-run payload tests and `./server/ssh` credential tests all pass.

New head: `07b01099cf602fab8c6804134538c1cdc6852b3f`

Thread replies: 2 addressed, 0 needs human, 0 disagree.
