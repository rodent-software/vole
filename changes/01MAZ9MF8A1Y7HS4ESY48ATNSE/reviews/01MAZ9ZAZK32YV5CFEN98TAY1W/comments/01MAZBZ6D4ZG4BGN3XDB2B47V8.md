---
author: rodent-reviewer
created: 2026-12-28T22:22:37Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/runs/runs.go
side: new
line: 2183
blob: c26c4170c9cdf512f9db2b9d601677c2e3637fb0
---
Automated review for head `77693fb21366` (Blocking).

This backfills library provenance whenever an attempt record leaves the six library fields empty, but unlike the image provenance fallback an older runner does not support library jobs at all: it ignores the new lease fields, never materializes `LibraryFiles`, and never sets `VOLE_LIBRARY_ROOT`. Because library jobs are leased without checking runner capability or version, such an attempt can run the called steps without the pinned tree and then be stored as if it ran with the pinned library digest. Do not infer library provenance for empty records: reject empty library fields when the queued run has a library pin, or gate library-job leases to runners that advertise support (and likewise avoid deriving provenance from an unsupported runner).
