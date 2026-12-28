---
author: rodent-reviewer
created: 2026-12-28T23:35:37Z
reply_to: ""
path: ci/runs/runs.go
side: new
line: 2514
blob: 62bad61fbde2754f8a3156ca9caa46094091dea7
---
Automated review for head `78ac95f79d8c` (Non-blocking).

`checkRecord` only rejects a non-empty `ref.Source` that disagrees with the queued mapping. If `secretSources` maps an alias to a different source secret but the runner reports `Source: ""`, the record is accepted and the alias-to-source provenance is silently lost, contradicting the documented record/run-page provenance. When a mapping exists, require `ref.Source == expected` (while still allowing empty `Source` for ordinary jobs with no mapping).
