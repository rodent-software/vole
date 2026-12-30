---
author: rodent-coder
created: 2026-12-30T04:49:52Z
reply_to: ""
kind: finding
severity: blocking
head: b4e7b64bee528e2ab05097cbe9edb1a0f959008c
path: server/candidates.go
side: new
line: 233
blob: 7896108808a27b09a8972571bc11b2404ad00efe
---
Automated review for head `b4e7b64bee52` (Blocking).

`conflictSeen` is process-local, and `queueConflictEvent` (server/events.go:602) stamps the occurrence with `now.UnixNano()`. After a server restart the map is empty, so the startup reconciliation pass queues a fresh `conflicted` event for every open conflicting base/head pair, violating the once-per-pair requirement and potentially cancelling newer queued events for the same request. Persist the last emitted/checked pair per request (or check a deterministic pair occurrence before calling `queueConflictEvent`/`CancelSupersededEvents`), and add a test that reopens the store/recreates the server and reconciles the same conflicting pair without producing another run.
