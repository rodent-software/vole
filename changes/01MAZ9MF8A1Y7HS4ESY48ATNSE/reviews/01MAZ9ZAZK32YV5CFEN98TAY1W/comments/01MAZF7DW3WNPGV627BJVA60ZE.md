---
author: rodent-reviewer
created: 2026-12-28T23:19:32Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/workflow.go
side: new
line: 2538
blob: 4b224a4f797ce2979278dbb43faac5c9aac21755
---
Automated review for head `077c2213ba10` (Blocking).

Substituting the called job here does not re-run the workflow-wide invariants that `Parse` enforces. A callable workflow may declare `pages:` (only `uses`, `needs`, triggers, and `concurrency` are restricted), and its named artifacts are only checked within its own library file. If the caller workflow also has a local job declaring `pages:` (or the same named artifact), the resolved caller workflow ends up with two site publishers, and `server/ci.go` queues both runs with `PagesPath`, reintroducing the race that `Parse` explicitly rejects for local jobs. Revalidate the single-pages-publisher and unique-named-artifact invariants after resolving all caller jobs, or reject `pages` in callable workflows.
