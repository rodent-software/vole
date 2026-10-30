---
author: keenan
created: 2026-10-30T20:17:50Z
reply_to: ""
---
Stage 1 is implemented as #114, stacked on #112 (base
`perf/fewer-git-processes`), so it can be reviewed while that one waits for an
approval. It adds the requests, comments, approvals, closes and artifacts tables
and switches the header badge, the change list and the release artifact list to
the index. Conversation pages still read their record from git, as planned.

Git calls per page on the fixture: issues list 5 → 2, change list 6 → 3,
releases 6 → 3, commits 7 → 4, overview 19 → 6 on a repeat view.

Next is stage 2 (FTS5 documents table and the search surfaces), which needs the
`sqlite_fts5` build tag in the verify workflow, packaging, and CONTRIBUTING.md.
