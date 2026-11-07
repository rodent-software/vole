---
author: keenan
created: 2026-11-07T01:25:07Z
reply_to: ""
---
CI caught a real race, now fixed in `786d7ce`.

```
--- FAIL: TestSeveralSessionsLeaseDifferentJobs (0.20s)
    testing.go:1619: TempDir RemoveAll cleanup: unlinkat
    /tmp/TestSeveralSessionsLeaseDifferentJobs.../001: directory not empty
FAIL	github.com/rodent-software/vole/server/ssh	2.088s
```

The test was the trigger, not the cause. The harness removes its temporary directory
as the last cleanup step, but `Server.Close()` only closed the listener: every
connection handler, and every session goroutine under it, kept running past that
point — free to write into a directory the test was already deleting. Opening four
runner sessions in one test made the window easy to hit; the CI machine's timing did
the rest. It reproduces in about one run in a handful on a loaded machine, and never
on an idle one, which is why nothing had caught it before.

**Fix: "closed" now means nothing this server started is still running.**

- `Serve` registers each connection in `live` and adds it to a `handlers` WaitGroup
  under the same lock `Close` takes, so every handler is either registered before the
  wait starts or never started.
- `handleConn` waits for its session goroutines before returning, so the connection
  handler is not done until the work it started is.
- `Close` ends the listener, closes the live connections, and waits. The wait is
  bounded at 10 s and logged (`closeGrace`): a git process stuck on a dead filesystem
  must not hold up a shutdown, and everything a healthy handler does on disconnect
  takes microseconds.
- A lease parked on the queue answers on `Close` too (a `done` channel in the same
  `select`), instead of making the wait sit out its 25-second window. `Serve`'s
  existing `Runs.Drain()` already did this for `vole serve`; this covers a `Close`
  that arrives without one.
- Closing a closed server is now a no-op rather than an `ErrClosed` from the
  listener: every caller is a shutdown path, and none of them can act on it.

**Test**: `TestClosingTheServerEndsItsConnections` pins the contract — after `Close`,
the client's session ends promptly instead of hanging.

**Verification**: `gofmt`, `go vet`, `go test -race -tags sqlite_fts5 ./...` clean,
`vole workflow run verify` ok, and the CI command (`go test -race -count=1 ./...`)
run twice in a 2-CPU container: `server/ssh` ok in 69 s and 61 s.

That is on top of the drain change in `f642e0a`; the CR is ready for review again.
