---
title: "Fix flaky tests in CI"
state: closed
author: keenan
created: 2026-12-29T02:12:08Z
labels:
  - flaky
assignees:
  - rodent-coder
---
## Goal

Track and fix flaky tests we encounter in CI. Every flaky test observed should be made deterministic, not just retried until green.

## Observed flaky failures

1. **`internal/sshwire` — `TestExecWithoutAnExitStatusFails`**
   - Failed in verify run `01MAZQDMN5QFX7303QVYX05R32` attempt 2 (2026-12-29 01:56 UTC), then passed on rerun attempt 3.
   - Failure:
     ```
     --- FAIL: TestExecWithoutAnExitStatusFails (0.00s)
         sshwire_test.go:129: error "the session was cut short: read unix @->/tmp/sshwire-1573717858/ssh.sock: read: connection reset by peer" does not say what was missing
     ```
   - The test expects a missing-exit-status diagnostic, but the server/client socket connection can be reset before that diagnostic is observed. Make the assertion accept only the actual intended missing-exit-status failure path (or make the test coordinate the close/half-close deterministically) rather than racing connection reset.

2. **`server` — `TestFrontDoorSocketIsPrivateAndReplaceable`**
   - Previously observed intermittently failing with:
     ```
     a stale socket was not replaced: ssh socket /tmp/vole-fd-.../ssh.sock is in use by another vole serve
     ```
   - Passes on rerun. Audit startup/replacement ordering and stale-socket detection so the test and server behavior are deterministic, including parallel test execution and cleanup.

## Requirements

- Fix both tests' root causes (and any other flaky tests found while auditing), not by adding sleeps/retries or weakening coverage.
- Audit neighboring socket/server lifecycle tests for similar races (especially tests that bind Unix sockets in temp dirs).
- Add stress/repeat runs (for example targeted `go test -count=100` / race runs) or deterministic synchronization where appropriate to make the fixes credible.
- Keep existing coverage floors, cross-platform CI, and lint/vet clean.
- If another flaky test is encountered in CI, append its run id, failure output, and status here so we fix the whole class.
