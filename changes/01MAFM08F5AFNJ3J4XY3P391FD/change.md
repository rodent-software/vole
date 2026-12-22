---
title: "Fix runner cleanup on a failed start and ensure /dev/fd in release repo step"
state: open
author: keenan
base: main
head: 413671cbc34d7c94a6860675270e6d74319f2672
head_ref: fix/runner-start-cleanup
created: 2026-12-22T19:35:10Z
---
A failed executor Start can return a nil sandbox with its error; assigning it to jobBox before checking the error made fail() dereference nil in stopSandbox and crash the whole runner process. Keep the placeholder sandbox on a nil start and guard stopSandbox. Also create /dev/fd in the release package-repository step, because the minimal Paca guest has no /dev/fd and repo-add process substitution needs it.

Checks: go test ./ci/agent ./ci/execute/...; vole workflow check.
