---
title: "Two server tests fail on a slow host instead of testing their subject"
state: closed
author: keenan
created: 2026-11-10T17:32:29Z
labels:
  - ci
  - testing
assignees:
  - keenan
---
`verify` failed twice on `cli-help-table` (runs `01M735X7YXH9A1YGET0BHSEYCM` and `01M7369EJY4GZY80R33MKVHMFK`) while the runner host was at ~50-60% CPU steal. Two tests failed, and neither is about the code under test:

```
--- FAIL: TestWorkflowRefusesAStaleSiteDeploy      (server/ci_pages_test.go:166)
    stale run did not explain itself:
    === demo · site · main @ d21b639c
    --- build the site
    the runner has 935.9 MiB free, below its 2.0 GiB reserve; stopping the job
    so the machine does not fill (--disk-reserve)
    step "build the site" exited 1

--- FAIL: TestHandshakeDeadlineIsClearedForTheSession  (server/ssh/limits_test.go:267)
    dial: ssh: handshake failed: EOF
```

## Why

1. **`TestWorkflowRefusesAStaleSiteDeploy`** starts its held runner with `exec.Command(binPath, "runner", …)` instead of `f.runnerCmd`, so it misses the `--disk-reserve 0` that `c284cb2` added for exactly this reason. Inside a CI job `/tmp` is the runtime's 1G tmpfs, a nested runner can never meet the 2G default, and the build dies at the first one-second disk check — so the stale run fails for the wrong reason and the log never says "the site was not deployed". The other seven test-spawned runners use the helper.

2. **`TestHandshakeDeadlineIsClearedForTheSession`** configures a 100 ms handshake deadline and then dials. The test is about the session outliving the deadline, not about the handshake fitting inside it; on a loaded machine the server cuts the client's own handshake and `dial` fails with EOF. `TestHandshakeSlowlorisIsCutOff` uses 150 ms but only requires the idle connection to be cut within 3 s, so a slow host cannot fail it.

## Scope

Test-only. No product behaviour changes.

- Use `f.runnerCmd` in that one test, and give its two run-state waits enough headroom for a slow host.
- Give the handshake test a deadline that a loaded machine can meet, and keep sleeping past it, which is the property under test.

## Acceptance criteria

- [ ] Both tests pass on a machine under heavy CPU contention, where they fail today.
- [ ] `go test -race ./server/... ./server/ssh/...` passes repeatedly (no wall-clock assumptions left in either test).
- [ ] `vole workflow check` and `vole workflow run verify` pass.
