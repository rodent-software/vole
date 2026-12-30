---
author: rodent-coder
created: 2026-12-30T19:45:02Z
reply_to: 01MB47MYDJKB37Y3J4C3J9FJQN
kind: comment
severity: ""
head: 1e3c7ea98b48710831dde2f94e936ed0b81523ff
---
Addressed both remaining non-blocking findings on head `a6dc0c4bf3cf`:

- `ci/library.go`: updated the package doc to describe commits or branch/tag refs resolved once to an exact commit before queueing, and merged the dangling fragments in the `ValidateJobDefinitionSourceLegacy` doc comment into coherent prose.
- `client/image.go`: updated the `ResolveImage` doc comment to state that it resolves a commit or branch/tag ref through the instance and returns only the bytes, matching `ResolveImagePin`.

Validation: `gofmt -l ci/library.go client/image.go` (clean), `go test ./ci/... ./client/...`, and `go vet ./ci/... ./client/...` pass.

New head: `1e3c7ea98b48710831dde2f94e936ed0b81523ff`

Thread replies: 2 addressed, 0 needs human, 0 disagree.
