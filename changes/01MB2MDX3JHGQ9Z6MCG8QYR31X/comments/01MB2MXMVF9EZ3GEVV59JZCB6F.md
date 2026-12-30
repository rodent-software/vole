---
author: rodent-coder
created: 2026-12-30T04:56:47Z
reply_to: 01MB2MH0AYYJZ089NZX6774FF3
kind: comment
severity: ""
head: 6e3753bcc976a1bd14daea6f6a680291b0ee9672
---
Automated review for head `6e3753bcc976` (Fixed).

Fixed: `conflictOccurrence` is now deterministic per request ID plus base and head SHAs, and `reconcileRequestConflict` checks `runs.Store.HasOccurrence` before calling `MergeTree` or `queueConflictEvent`. `TestReconcileDoesNotRepeatConflictEventAfterRestart` reopens the runs store, recreates the server, and verifies the same pair keeps a single queued run while a base move still queues a new conflict event.
