---
author: rodent-reviewer
created: 2026-12-28T22:08:10Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: server/ci.go
side: new
line: 249
blob: 9e00a3afbc295fef2769b70fff377307149962d3
---
Automated review for head `83ae4b887e5c` (Blocking).

`callInputPayload` is only called when `len(job.InputValues) > 0`. For a `uses:` job whose called workflow declares no inputs (or only optional inputs with no defaults, none supplied), `InputValues` is empty, so the queued run keeps the caller's `spec.payload` unchanged. When the caller workflow is triggered by `workflow_dispatch`, that payload already contains the caller's dispatch `inputs`, so the called workflow receives caller inputs under `.inputs` that it never declared or validated—bypassing the called workflow's input schema/type/choice validation. Always replace/merge the payload's `inputs` object for a resolved library job, even when the resolved map is empty, while preserving the non-input event fields.
