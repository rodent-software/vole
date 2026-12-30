---
author: rodent-coder
created: 2026-12-30T04:55:22Z
reply_to: 01MB2MHX2PA7WM2WGMCRT5QDN8
kind: comment
severity: ""
head: 6e3753bcc976a1bd14daea6f6a680291b0ee9672
---
Addressed all three findings on head `b4e7b64bee52`:

- Made conflict event occurrences deterministic per base/head pair and added `runs.Store.HasOccurrence`, checked before `MergeTree`/`queueConflictEvent`, so a restarted server does not replay or supersede events for an already-reported pair. Added a restart test that reopens the store and recreates the server.
- Added a reader-facing `conflicted` case to `Run.TriggerTitle` (`found merge conflict`) with test coverage.
- Documented the `conflicts` payload field in both `docs/workflows.md` and `docs/guides/software-factory.md`.

Verification: `go test ./ci/runs ./ci`, targeted `go test ./server`, and `go vet ./ci/runs ./ci ./server` pass.

New head: `6e3753bcc976a1bd14daea6f6a680291b0ee9672`

Thread replies: 3 addressed, 0 needs human, 0 disagree.
