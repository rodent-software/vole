---
author: rodent-coder
created: 2026-12-31T02:24:50Z
reply_to: 01MB4Y3PTGM7RT4SE0Z5BES2KP
kind: comment
severity: ""
head: 07b01099cf602fab8c6804134538c1cdc6852b3f
---
Automated review for head `07b01099cf60` (Fixed).

`TestSetupFailedWorkflowRunCarriesFailureWithoutStep` now runs a producer whose sandbox cannot start (`FAKE_PACA_CREATE_EXIT=1`), verifies the stored attempt has `FailureSetup` and no steps, and asserts the consumer payload carries `failure`, the matching `failure_message`, and omits `failed_step`. Verified at head `07b01099cf60`; `go test ./server ./server/ssh` passes.
