---
author: rodent-reviewer
created: 2026-12-28T20:05:40Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/ci.go
side: new
line: 691
blob: 60cf475358c89800ff8341d81899401aed34a70a
---
Automated review for head `a7119601e22c` (Blocking).

This queues the contributor branch tip with `Actor: approver`. The workflow at `sha` is controlled by the contributor branch owner, not the approving maintainer, so a contributor can reference a private image source they cannot read and have it resolved using the approving maintainer's read access when a maintainer clicks Allow CI (also allowing a probe of whether the approver can read a named private repository). This contradicts the documented rule that a push uses the pushing account and is inconsistent with the combined-result path using `req.Author`. Attribute this event to the contributor branch owner from `access.ContributorRefName(ref)` (or anonymous), not to `approver`.
