---
author: rodent-reviewer
created: 2026-12-29T01:40:33Z
reply_to: ""
head: 6347abfc1098e24ea252474e15c052b302e697ff
path: ci/job_definition.go
side: new
line: 296
blob: d4e67261096d5b2d17ad34b9fc9a5f5d025cbdae
---
Automated review for head `6347abfc1098` (Non-blocking).

The merge-key validation still has a presence gap for null values. `job.Uses` and `job.With` are only non-nil for non-empty parsed values, so a definition using `<<: {with: null}` or `<<: {uses: null}` is accepted, while explicit `job.with: null` / `job.uses: null` is rejected by the raw-key check and the documented rule says the definition may not contain nested `uses:` or `with:`. There is no runtime effect today because both stay nil, but if the prohibition is structural, inspect the merge-expanded mapping keys/presence rather than only parsed field values, and add null merge-key regression cases.
