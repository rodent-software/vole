---
title: "Run the exec verbs on a session, not an SSH channel"
state: merged
author: keenan
base: main
head: 5ff8dfc964d8e05c5f5b7a8ec5e5f229178e5e4c
head_ref: ssh-session-abstraction
closes:
  - 01M7N9H93FDXJJQQ36K1W8P14F
created: 2026-11-17T18:29:57Z
merged_base: 22e290b01911a1b71765c6cb7a7e4812a61f2235
merged_head: 5ff8dfc964d8e05c5f5b7a8ec5e5f229178e5e4c
merged_by: keenan
merged_at: 2026-11-17T20:17:43Z
---
## Why

This is the enabling change for the front door in #302, designed in #268.

Every verb behind the exec request took an `*xssh.Channel`, and the two that answer the request took the `*xssh.Request` as well. That is twenty functions coupled to the SSH transport. The front door needs the same verbs, applying the same ACL and run-scope checks, for a forced command that reached the service over a local socket — so either the handlers stop naming a transport, or the second transport grows a second copy of the access rules.

## What it does

`server/ssh/session.go` introduces `Session`:

```go
type Session interface {
	io.Reader
	io.Writer
	Stderr() io.Writer
	Accept() error
	CloseWrite() error
	Exit(code int)
	Close() error
}
```

`sshSession` is the one implementation that knows what an SSH channel is: it wraps the channel and the exec request, and it is where `Accept` (the request reply) and `Exit` (the `exit-status` request) now live. The standalone `exit` helper is gone.

Every handler — `exec`, `serveLFS`, `serveAdmin`, `serveSecret`, `serveChannel`, `serveRun*`, `serveChangeMerge`, `serveChangeStatus`, `serveWorkflowDispatch`, `serveRunner`, `openRunFor` — takes `Session`. `serveLFS` loses its `*xssh.Request` parameter because it only used it to reply.

The handlers keep their names, bodies, order, and messages. `server/ssh` outside the connection layer no longer imports `xssh` at all; the nine files that imported it only for a parameter now do not.

## Why there is no behaviour change

The mapping is mechanical and the existing SSH tests are untouched apart from none at all: they exercise the handlers through a real SSH client, which is the behaviour being preserved, and they pass unmodified.

The seam itself is covered by `server/ssh/session_test.go`:

- `TestVerbsRunOnALocalSession` runs `vole-whoami` and `git-upload-pack 'demo.git'` over SSH and over a `Session` with no channel behind it, and compares stdout, stderr, and the exit status. That covers both the in-process path and the subprocess path (git's stdin/stdout/stderr plumbing), and it asserts the request is accepted and a status is reported.
- `TestRefusalRunsOnALocalSession` covers the shared refusal path: answered on the session with status 1, nothing executed.
- `TestSessionWithoutRequestAccepts` covers the session the connection layer builds only to report that a refused shell has no request to answer.

One note on the git case: a client that closes stdin without a want list gets git's own `fatal: the remote end hung up unexpectedly` and status 128. That is what both transports do today, so the test compares the two rather than asserting a nicer answer; the point is that the local path must not change the bytes.

## Verification

Run in this tree:

- `gofmt -l .` — clean
- `go vet ./...`, `go build ./...` — clean
- `CGO_ENABLED=1 go test -tags sqlite_fts5 -race -count=1 ./...` — pass
- `./vole workflow check` — 3 workflows ok
- `./vole workflow run verify` — **passed, all steps**, in the workflow image (format, vet, build, licenses, govulncheck, packages, deployment files, Markdown links, generated CLI reference, docs, race tests)

`docs/cli.md` is unchanged because no command or flag changed.

## What comes next

- #304 adds the token store and the `ssh-authorized-keys`, `ssh-exec`, and `ssh-shell` commands.
- #305 adds `ssh_listen`, the local request socket in `vole serve`, and sshd's host key in leases, and brings the full cross-transport equivalence test over every verb.

Closes #303. Part of #302.
