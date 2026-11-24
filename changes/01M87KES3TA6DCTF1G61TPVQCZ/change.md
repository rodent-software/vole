---
title: "Copy a prepared instance per test, and act on a push or a finish at once"
state: merged
author: keenan
base: main
head: a33f2d01d6667cbbc4e8f29be5e11fc3730df1f3
head_ref: queue-latency-and-test-speed
closes:
  - 01M87KDS5D5GCB5XGG4MW1NDQC
created: 2026-11-24T20:20:18Z
merged_base: 32eefb58a7206f46dfbc280b2d038894e4db865e
merged_head: 51c4cc6696408cc65769a627f656ec78288299f6
merged_by: keenan
merged_at: 2026-11-24T21:37:08Z
---
Closes #371.

The verify job is mostly `go test -race ./...`, and most of that is the `server`
package. Two things made it slow, and both are also latency a person feels.

## What the numbers were

On a 16-core machine, summing per-test elapsed from `go test -json` (so
parallelism cannot hide it): **332 tests, 650 s of accumulated time**, about
48 s of wall clock at sixteen parallel tests.

- 253 of those tests build an instance from an empty directory. That costs
  ~550 ms per fixture (~750 ms under `-race`), of which ~425 ms is `forge.Open`
  creating schemas: `index.Open` on a new file is **226 ms**, `runs.Open`
  **152 ms**, nearly all of it DDL through `modernc.org/sqlite`. Opening the
  same files again is 3 ms and 17 ms — the cost is the schema, not the open.
- The push spool was read on a one-second ticker, the lease janitor swept every
  five seconds whatever the lease was, `waitForRun` polled at 100 ms, and a
  merge-when-ready waited for the landing sweep both after being armed and after
  its combined result was stored.

## What changed

**Fixtures copy a prepared instance.** `TestMain` builds one data directory with
every schema and no rows; a fixture copies it (a handful of small files) instead
of creating the schemas again. `waitForRun` polls every 20 ms.

**A push is consumed in a quarter second.** The spool is read every 250 ms and
once at startup; a restart now picks up what landed while the instance was down
instead of waiting for the first tick.

**The lease sweep follows the lease.** `leaseSweep` is a quarter of the lease,
capped at five seconds and floored at 100 ms, so the default minute-long lease
behaves exactly as before while a short lease no longer looks dead for longer
than it exists. It has a table test.

**An armed landing looks now.** Arming notifies the landing worker through the
run store (`Store.OnArm`, tested in `ci/runs`), and a stored run result notifies
it from the SSH session that reports the result (`ssh.SetRunFinished`). Both
paths run the same full gate as before; the five-second sweep remains the safety
net, so this only removes up to five seconds of waiting after a decision that
was already made.

**Test-local waits match the new timers:** three spool ticks instead of a
1.5 s sleep where a test proves nothing was queued, 25 ms polls instead of
100 ms for state the server has already changed, and the two workflow steps that
sleep only to stay running while the test inspects them are half as long.

## Result

- `server`: **650 s → ~275 s** of accumulated test time over the same 332 tests
  (about 2.3x).
- In the verify container (image cached): the `server` package under `-race`
  goes from **47.7 s to about 35 s**, and the whole verify job is roughly
  **75 s**. Wall-clock figures on this host vary with load; the accumulated
  figure and the per-package numbers are the stable ones.

## Not done

- `forge/index` (44 tests, 32 s accumulated) and `server/hook` (44 tests, 23 s)
  each create their own schema per test the same way the server fixtures did. A
  shared template would help them, but it means touching their test helpers
  rather than one function in `TestMain`; worth its own change if it matters.
- The biggest remaining server tests are CLI round trips — every `vole` write is
  an SSH `whoami`, a commit and a metadata push through the pre- and
  post-receive hooks, about 0.5 s each. That is the product's shape, not a test
  problem.
- Nothing here changes what a test asserts, and `-shuffle=on` still passes.
