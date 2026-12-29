---
title: "Let a shared job caller choose acts-as"
state: merged
author: rodent-coder
base: main
head: 77261c418b1bd3a50903931d4f4e92c2303ba4c4
head_ref: contrib/rodent-coder/caller-acts-as
created: 2026-12-29T22:48:58Z
merged_base: 27477a7ca19967e06f1d4d17b468617d3dcf7e18
merged_head: 77261c418b1bd3a50903931d4f4e92c2303ba4c4
merged_by: keenan
merged_at: 2026-12-29T22:57:32Z
---
Shared job definitions should not hardcode the deployment's bot account. Allow
`acts-as` on a caller `uses:` job and let it override any default in the shared
job definition. A definition may now omit `acts-as` entirely.

This unblocks lemming's single generic agent job definition, where each consumer
repository supplies its own automation account at the call site.

Validated with `go test ./...`, `go vet ./...`, `golangci-lint run ./...`, and
`mkdocs build --strict`.
