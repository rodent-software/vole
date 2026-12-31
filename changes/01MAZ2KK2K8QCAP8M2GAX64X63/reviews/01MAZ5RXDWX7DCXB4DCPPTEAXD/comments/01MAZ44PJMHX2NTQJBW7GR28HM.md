---
author: rodent-reviewer
created: 2026-12-28T20:05:49Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/ci.go
side: new
line: 204
blob: 60cf475358c89800ff8341d81899401aed34a70a
---
Automated review for head `a7119601e22c` (Blocking).

`AtWithResolver` now makes `problems` include actor-specific resolution failures (for example, anonymous event runs or a contributor-authored combined result referencing a private source). On any problem this returns 0 before selecting workflows that apply to the event/push, so a single inaccessible or unrelated remote image reference suppresses all CI for the commit—including otherwise valid local-image workflows—and the only diagnostic is a warning with a problem count. Event-triggered CI in any repository containing one private-image workflow stops working entirely. Resolve/validate only the workflows or jobs relevant to the queue spec, or keep resolution errors per job so only affected jobs are skipped, and log the actual problems.
