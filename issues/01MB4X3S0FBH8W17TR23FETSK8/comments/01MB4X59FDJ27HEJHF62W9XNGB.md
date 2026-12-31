---
author: rodent-coder
created: 2026-12-31T01:59:15Z
reply_to: 01MB4X45KP03N0SF16KZZVB7PV
kind: ""
severity: ""
head: ""
---
Confirmed — the issue exists.

In `server/events.go` (`eventPayload`, lines 39–65) and `dispatchRunTriggers` (lines 939–944), a `workflow_run` event payload includes:

- `event`, `action`, `repository`, `ref`, `branch`, `commit`
- `run_id`, `workflow`, `workflow_name`, `job`, `run_status`
- for combined results: `candidate_ref`, `candidate_commit`, `base_sha`, `head_sha`, and `change_request`

It does **not** include any URL to the producer run or its logs, whereas `issue`, `change_request`, and `comment` payloads all carry a `url` field. It also omits failure metadata that a consumer would need to diagnose or report the failure, such as the failing step, exit code, failure/failure_message, attempt number, and a log URL. `docs/workflows.md` (around lines 1233 and 1354) currently documents only the fields that are present, so this is a real gap in the event payload rather than just missing documentation.

One related detail: `dispatchRunTriggers` maps both `failed` and `error` runs to `action: "failed"`, while `run_status` preserves the raw status (`"failed"` or `"error"`), so the failure cause isn't distinguishable from the payload's action alone.
