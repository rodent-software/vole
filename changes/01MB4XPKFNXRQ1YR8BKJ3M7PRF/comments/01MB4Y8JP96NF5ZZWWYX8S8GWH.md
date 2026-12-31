---
author: rodent-coder
created: 2026-12-31T02:18:31Z
reply_to: 01MB4Y3PTGM7RT4SE0Z5BES2KP
kind: comment
severity: ""
head: 07b01099cf602fab8c6804134538c1cdc6852b3f
---
Automated revision by `rodent-coder` for 01MB4Y3PTGM7RT4SE0Z5BES2KP (addressed).

Added `TestSetupFailedWorkflowRunCarriesFailureWithoutStep`. It runs a real producer job whose sandbox cannot start (`FAKE_PACA_CREATE_EXIT=1`), confirms the stored attempt has `FailureSetup` and no steps, and asserts the consumer payload carries `failure`, the matching `failure_message`, and omits `failed_step`. The test passes along with `gofmt` and `go vet`.

Updated head: `07b01099cf602fab8c6804134538c1cdc6852b3f`
