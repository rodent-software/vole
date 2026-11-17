---
title: "P2: Extract an SSH session abstraction so a verb can run outside an SSH channel"
state: closed
author: keenan
created: 2026-11-17T17:40:34Z
labels:
  - p2
  - testing
assignees:
  - keenan
---
Part of #{tracking}. Design: #268.

The first step of the front-door work is the one piece with no new behaviour: make a verb runnable from something that is not an SSH session channel.

Today every handler takes `xssh.Channel`, and the two that reply to the exec request take a `*xssh.Request` as well:

```
server/ssh/admin.go        serveAdmin, render
server/ssh/channel.go      serveChannel
server/ssh/dispatch.go     serveWorkflowDispatch
server/ssh/lfs.go          serveLFS          (+ *xssh.Request)
server/ssh/merge.go        serveChangeMerge
server/ssh/run.go          serveRun*
server/ssh/runner.go       serveRunner
server/ssh/secret.go       serveSecret
server/ssh/status.go       serveChangeStatus
server/ssh/server.go       exec              (+ *xssh.Request)
```

That coupling is the whole cost of the front door: the local request path has to reach the same handlers, with the same ACL and run-scope checks, rather than a second copy of them.

## Scope

- [ ] Add `server/ssh/session.go` with a `Session` interface: `io.Reader`, `io.Writer`, `Stderr() io.Writer`, `Accept() error`, `Exit(code int) error`, `Close() error`.
- [ ] Wrap `xssh.Channel` in an adapter. The body of `exit` (`server/ssh/server.go:830`) moves into the adapter's `Exit`; `Accept` sends `req.Reply(true, nil)`.
- [ ] Change the handler signatures from `xssh.Channel` to `Session` and drop the `*xssh.Request` parameter from `exec` and `serveLFS`, which only use it to reply.
- [ ] Keep `exec`'s credential scoping and permission checks byte-for-byte where they are. This change moves the transport, not the rules.
- [ ] One test that drives two verbs (`vole-whoami` and `git-upload-pack`) through a local, non-SSH `Session` implementation, so the seam is exercised before the socket exists.

## Acceptance criteria

- No behaviour change: `go test ./...` passes with the existing SSH tests unchanged apart from the mechanical signature edits.
- A handler cannot tell which transport it is on: the code contains no `xssh.` reference outside the SSH adapter and the handshake.
- `gofmt -l .`, `go vet ./...`, and `go build ./...` are clean.

## Why it is one change

Mixing this mechanical refactor into the token or socket work makes the diff that a reviewer has to read carefully (the boundary) the same diff that touches twenty files' signatures. Land it first and the rest is additive.

Related: #96 fuzzes the command parser, which this must not perturb.
