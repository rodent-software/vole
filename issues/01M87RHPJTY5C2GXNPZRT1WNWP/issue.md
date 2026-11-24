---
title: "A run that never reports is diagnosed as a bare timeout"
state: closed
author: keenan
created: 2026-11-24T21:49:16Z
labels:
  - testing
assignees:
  - keenan
---
https://rodent.software/vole/runs/01M87NNA9TKH7PCNNM209JKFN2 failed the verify
suite with:

    --- FAIL: TestRunArtifactsArePrivateForPrivateRepos (11.76s)
        artifacts_test.go:224: no matching run after 10s; saw 1 run(s): [0xc026464e08]

The test pushes a workflow, waits for the run to be queued, runs the runner
`--once`, and then waits ten seconds for the run to report success. The runner
process exited zero, so its result was either reported or never sent; the run
was still not successful after ten seconds.

Two things make this hard to act on.

**The message says nothing.** `waitForRun` formats the run slice with `%+v`,
which is a pointer per run. Whether the run was queued, running, failed or
waiting on a lease is the only thing that matters after a timeout, and none of
it is printed.

**A failed job looks like a timeout.** The artifact tests wait for
`StatusSuccess` alone, so a job that ran and failed is reported as "no matching
run" and the log that says why is never shown.

On whether this is new: the same tree's branch verify
(01M87NMZYYZPSPB6MZYT9YFSJA) passed, and an earlier combined result on main
(01M87MR0TTH1TG6GPA36MF391F, before this branch existed) failed eight tests with
the same class of timeout. The lease change in #372 cannot orphan a finished
attempt either: a requeued run keeps its owner and `RecordAttempt` accepts the
late record, which `TestRecordAttemptAcceptsALateFinishBeforeAnotherLease`
already pins. So the transient itself is still unexplained; this issue is about
making the next occurrence say what happened.

Acceptance: a timed-out wait names each run's id, status, attempt and lease
deadline; the artifact tests report a failed job with its exit code and log
instead of a bare timeout.
