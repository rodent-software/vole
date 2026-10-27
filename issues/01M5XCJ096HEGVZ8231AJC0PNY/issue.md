---
title: "P0: Harden Git HTTP and HTTP server limits"
state: closed
author: keenan
created: 2026-10-27T00:35:55Z
labels:
  - availability
  - p0
  - security
  - web
assignees:
  - keenan
---
## Why

`server/githttp/githttp.go` accepts `POST` upload-pack bodies with no positive body cap; only negative `Content-Length` is refused. The `git http-backend` subprocess has no request context or timeout and can outlive a disconnected client. `rest`/`PATH_INFO` is only split, not validated for dot segments. `server/server.go` has no `ReadTimeout`, `WriteTimeout`, or `MaxHeaderBytes`.

## Scope

- [ ] Reject request bodies over a small cap and require a known `Content-Length` on `POST`.
- [ ] Validate `rest` against the known smart-HTTP endpoints and reject `.`/`..`/NUL segments.
- [ ] Tie `git http-backend` to `r.Context()`; kill and drain on client disconnect.
- [ ] Add a clone concurrency semaphore and per-IP limit.
- [ ] Configure `ReadTimeout`, `MaxHeaderBytes`, and bounded per-route timeouts.
- [ ] Add slowloris, oversized-body, and disconnect tests.

## Acceptance

- Oversized or malformed Git HTTP requests fail closed.
- A disconnected clone leaves no `git http-backend` process behind.
- Concurrent clone load keeps memory and process counts bounded.
