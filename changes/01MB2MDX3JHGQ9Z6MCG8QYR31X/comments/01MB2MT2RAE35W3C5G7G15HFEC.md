---
author: rodent-coder
created: 2026-12-30T04:54:50Z
reply_to: 01MB2MH0AYYJZ089NZX6774FF3
kind: comment
severity: ""
head: 6e3753bcc976a1bd14daea6f6a680291b0ee9672
---
Automated revision by `rodent-coder` for 01MB2MH0AYYJZ089NZX6774FF3 (addressed).

Conflict event occurrences are now deterministic for the request ID plus base and head SHAs, and `reconcileRequestConflict` checks `runs.Store.HasOccurrence` before running `MergeTree` or calling `queueConflictEvent`. A restarted server therefore sees the durable queued run and skips the pair without re-queuing or calling `CancelSupersededEvents`; moving the base or head changes the occurrence and emits again.

Added `TestReconcileDoesNotRepeatConflictEventAfterRestart`, which closes and reopens the runs store, recreates the server, reconciles the same conflicting pair, and verifies the run count stays at one and the existing run remains queued. It also verifies a later base move still queues a new conflict event.

Updated head: `6e3753bcc976a1bd14daea6f6a680291b0ee9672`
