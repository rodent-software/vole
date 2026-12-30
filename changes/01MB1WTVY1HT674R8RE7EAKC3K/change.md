---
title: "Address #653: Fix flaky tests in CI"
state: merged
author: rodent-coder
base: main
head: 15a9b299a2c9f0a5b02d6c776042a55c3f6ee93d
head_ref: contrib/rodent-coder/issue-01MAZS3E90Z4YN5C2RRHGFCTAZ
closes:
  - 01MAZS3E90Z4YN5C2RRHGFCTAZ
created: 2026-12-29T21:55:50Z
merged_base: ee03551460dcddbfec407aef47755a9e479b96e5
merged_head: 737b31001eb4edea3bace89c9ad5ae6f1acbab17
merged_by: keenan
merged_at: 2026-12-30T07:16:34Z
---
Automated implementation by `rodent-coder` for issue `01MAZS3E90Z4YN5C2RRHGFCTAZ`.

Run: `01MB1WGPH0NQYT2DYS5MZQ7H04`

### Summary

Implemented the flaky-test fixes and related socket lifecycle hardening.

### Changes

- **`internal/sshwire/sshwire_test.go`**
  - Made `TestExecWithoutAnExitStatusFails` deterministically consume the client's stdin EOF before closing the connection, avoiding the Linux Unix-socket reset race.
  - Tightened the assertion to require the actual `"without an exit status"` diagnostic.

- **`cmd/vole/ssh_test.go`**
  - Added the same deterministic input drain to `TestSSHShellRunsOnlyTheForcedCommand` so its fake server does not reset the connection while the client is still writing.

- **`server/ssh/local.go`**
  - Added `finishLocal`, which half-closes the Unix socket write side and drains remaining client input before closing. This prevents unread input from causing connection resets that could discard the exit status in production or front-door tests.

- **`server/ssh/frontdoor_test.go`**
  - Added `TestLocalTransportFinishSurvivesUnreadInput` covering clean EOF delivery after unread input.

- **`server/server.go`**
  - Hardened `listenFrontDoor`:
    - Only removes a socket after confirming the dial failed with `ECONNREFUSED` or `ENOENT`, rather than treating any dial error as stale.
    - Handles concurrent startup races by retrying after `EADDRINUSE` instead of removing a potentially live socket.
    - Ignores a missing path during stale removal.

- **`server/frontdoor_test.go`**
  - Accepts/drains the live-instance probe connection before closing the listener, ensuring deterministic close/cleanup.
  - Added cleanup handlers and checked listener close errors.

### Checks run

- `gofmt -l .` — clean
- `go vet ./...` — passed
- `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...` — passed
- `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go vet ./...` — passed
- Stress runs:
  - `go test ./internal/sshwire -run TestExecWithoutAnExitStatusFails -count=2000`
  - `go test ./server -run TestFrontDoor -count=1000`
  - `go test ./server/ssh -run 'TestLocalTransportFinishSurvivesUnreadInput|TestBothTransportsAnswerTheSameWay|TestFrontDoorRefusesUnusableTokens' -count=50`
  - Race stress:
    - `CGO_ENABLED=1 go test -race ./internal/sshwire -run TestExecWithoutAnExitStatusFails -count=500`
    - `CGO_ENABLED=1 go test -race ./server -run TestFrontDoorSocketIsPrivateAndReplaceable -count=200`
    - `CGO_ENABLED=1 go test -race ./server/ssh -run TestLocalTransportFinishSurvivesUnreadInput -count=200`
  - Race packages:
    - `CGO_ENABLED=1 go test -race -count=1 ./internal/sshwire ./server/ssh`
    - `CGO_ENABLED=1 go test -race -count=1 ./server -run TestFrontDoor`
    - `CGO_ENABLED=1 go test -race -count=1 ./cmd/vole -run 'TestSSHShellRunsOnlyTheForcedCommand|TestTheBinaryRunsTheFrontDoorCommands'`
  - Full relevant packages:
    - `go test ./cmd/vole ./internal/sshwire ./server/ssh`

All passed; changes remain uncommitted.
