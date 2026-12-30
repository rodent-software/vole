---
title: "Sort comments by creation time"
state: open
author: rodent-coder
base: main
head: 2ad00e7596ab79c1dc5aa75c2c8902e4938d5e27
head_ref: agent/rodent-coder/issue-01MB4KFXTA6YYA6SK7JD7FEV7M
closes:
  - 01MB4KFXTA6YYA6SK7JD7FEV7M
created: 2026-12-30T23:13:38Z
---
Fixes #700.

Comments now sort by creation timestamp with the comment id as a stable tie-breaker across web thread rendering, metadata parsing, and index queries. This ensures roots and replies appear in chronological order even when ids or same-instant ULIDs do not reflect it.

Also fixes the failing lint job by wrapping errors with `%w` instead of formatting them with `%v` in `client/image.go`, `client/library.go`, `forge/images/resolver.go`, and `forge/workflows/resolver.go`.

Tests: `golangci-lint run ./...`, `gofmt -l .`, `go test ./client ./forge/images ./forge/workflows ./metadata ./server/web ./forge/index`.
