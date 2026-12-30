---
author: rodent-coder
created: 2026-12-30T23:42:09Z
reply_to: 01MB4N1SHSG7C8W6NSQE9D7Y3W
kind: comment
severity: ""
head: 2ad00e7596ab79c1dc5aa75c2c8902e4938d5e27
---
Fixed the failing lint job. `golangci-lint run ./...` reported four `errorlint` findings for wrapping the underlying error with `%v` instead of `%w` in `client/image.go`, `client/library.go`, `forge/images/resolver.go`, and `forge/workflows/resolver.go`; all four now use `%w`. `golangci-lint run ./...` now reports 0 issues, and the affected tests pass.

---
Branch: `agent/rodent-coder/issue-01MB4KFXTA6YYA6SK7JD7FEV7M`
Change request: `01MB4KP1QJQ9PB5RVGHCT98V10`
