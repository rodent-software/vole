---
title: "Test the handshake deadline and the site guard, not the machine"
state: merged
author: keenan
base: main
head: e48543eec150817b20c17a8b3d4f663be1c11609
head_ref: fix-slow-host-tests
closes:
  - 01M7389DZ8JY77W3AF1P10ZDRT
created: 2026-11-10T17:36:38Z
merged_base: c284cb2ca75465d85c5c07657d30c0ad31eb7af2
merged_head: e48543eec150817b20c17a8b3d4f663be1c11609
merged_by: keenan
merged_at: 2026-11-10T17:57:09Z
---
Two tests failed on `cli-help-table` because they were testing the machine rather than their subject. Both are test-only changes; no product behaviour moves.

## The failures

```
--- FAIL: TestWorkflowRefusesAStaleSiteDeploy      (server/ci_pages_test.go:166)
    stale run did not explain itself:
    the runner has 935.9 MiB free, below its 2.0 GiB reserve; stopping the job
    so the machine does not fill (--disk-reserve)

--- FAIL: TestHandshakeDeadlineIsClearedForTheSession  (server/ssh/limits_test.go:267)
    dial: ssh: handshake failed: EOF
```

`c284cb2` turned off the 2G disk reserve for test-spawned runners, because a test's `--dir` is on `/tmp` and inside a CI job `/tmp` is the runtime's 1G tmpfs. One call site in `ci_pages_test.go` still built its runner with `exec.Command` instead of `f.runnerCmd`, so the nested runner stopped the build at its first disk check — the stale run failed, but for the disk rather than for staleness.

The handshake test configured a 100 ms handshake deadline and slept past it. On a loaded host the server cut the test's own handshake, so `dial` returned EOF: the test failed for having made the deadline too tight to handshake under, which says nothing about whether the deadline was cleared for the session.

## The changes

- `TestWorkflowRefusesAStaleSiteDeploy` uses `f.runnerCmd`, and its terminal wait goes from 30s to 60s for a host that is merely slow.
- `TestTestRunnersComeFromRunnerCmd` fails when any test file starts a runner with `exec.Command(binPath, "runner"…)`, because this mistake is invisible on a workstation.

- `TestHandshakeDeadlineIsClearedForTheSession` no longer sleeps. `newRecordingHarness` wraps accepted connections in a `recordingConn` that records `SetDeadline` calls, and the test asserts what the server did: a non-zero bound for the handshake, then a zero one after it. No wall-clock assumption, no flakiness, and removing the clearing in `serveConn` fails it in 90 ms.

## Verification

- The new handshake test fails when `serveConn`'s `SetDeadline(time.Time{})` is replaced with a real deadline, and passes with it. That is the regression it is for.
- The guard test fails on the old `ci_pages_test.go` line and passes on the new one.
- Both suites pass under `-race` with 24 busy loops loading the machine: `server/ssh` 8× and `server` 2×.
- `vole workflow run verify` passes locally, including the race suite and the CLI-reference step.

The CI failure itself was host CPU steal on the runner (about 52–60%, measured with `sar`), which is a separate infrastructure question and does not need this change request.

Closes #266.
