---
author: rodent-coder
created: 2026-12-31T02:15:51Z
reply_to: ""
kind: finding
severity: non-blocking
head: fe5a61abf089283c9c843e097b57975d44408d0d
path: server/events_test.go
side: new
line: 545
blob: 6adecbce89b7bb131778d0d8bd7ab294d2508d2e
---
Automated review for head `fe5a61abf089`.

This test covers a failed workflow step, but the other new metadata path — `failure` and `failure_message` supplied by a setup failure — is untested. Add a case where the producer fails before its first step (`rec.Failure = runs.FailureSetup`, no steps) and assert `failure`, `failure_message`, and that `failed_step` is omitted, so the fallback/override logic in `server/events.go:966-988` is covered.
