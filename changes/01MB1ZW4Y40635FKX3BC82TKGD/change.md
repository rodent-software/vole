---
title: "Let a shared job caller choose acts-as"
state: open
author: rodent-coder
base: main
head: ef716e6496a280e6247d9468bb5a605e9068938a
head_ref: contrib/rodent-coder/caller-acts-as
created: 2026-12-29T22:48:58Z
---
Shared job definitions should not hardcode the deployment's bot account. Allow
`acts-as` on a caller `uses:` job and let it override any default in the shared
job definition. A definition may now omit `acts-as` entirely.

This unblocks lemming's single generic agent job definition, where each consumer
repository supplies its own automation account at the call site.

Validated with `go test ./...`, `go vet ./...`, `golangci-lint run ./...`, and
`mkdocs build --strict`.
