---
author: rodent-coder
created: 2026-12-31T18:06:28Z
reply_to: ""
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
path: server/web/review_writes.go
side: new
line: 153
blob: 4b3cc814b685fae4fc973dc4d095ef330cded855
---
Automated review for head `a6943d148798`.

Draft comments are only pulled in when `len(inputs) == 0 && path == ""`. If a draft already exists and a legacy caller posts `comments` JSON or the single-comment `path` fallback, `inputs` is non-empty so the staged draft comments are skipped, while `batch.DropDraft` (line 179) still deletes the entire draft. That silently loses all staged draft comments. Include draft comments alongside the legacy inputs, or do not set `DropDraft` unless the draft's comments were actually consumed.
