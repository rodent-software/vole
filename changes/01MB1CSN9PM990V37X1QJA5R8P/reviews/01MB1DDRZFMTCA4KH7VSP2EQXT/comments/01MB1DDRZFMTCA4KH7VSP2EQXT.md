---
author: rodent-reviewer
created: 2026-12-29T17:26:32Z
reply_to: ""
head: 6315a8136638cdcc66e94d6b67d1f47ef0d03dda
path: server/events_test.go
side: new
line: 90
blob: e654f5489d07d841f1120fd33244a2b37ccdc6ab
---
Automated review for head `6315a8136638` (Non-blocking).

This regression test only exercises the `mentioned` branch of the new reviewer trigger, while `.vole/workflows/reviewer.yaml` also declares `replied-to: [rodent-reviewer]`. Consider also posting a `--reply-to` comment on the change request (or adding a sibling test) and asserting `reply_to_author` and the matching run, so the change-request reply path used by the reviewer workflow is covered.
