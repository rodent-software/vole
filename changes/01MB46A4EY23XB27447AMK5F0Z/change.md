---
title: "Support mutable branch/tag refs for reusable workflow and image pins"
state: merged
author: rodent-coder
base: main
head: 1e3c7ea98b48710831dde2f94e936ed0b81523ff
head_ref: agent/rodent-coder/issue-01MB454Q2T7KMVG7MQD53B9PVX
closes:
  - 01MB454Q2T7KMVG7MQD53B9PVX
created: 2026-12-30T19:19:56Z
merged_base: c098c3c209d64a13ea5096c17dc5618543903f3f
merged_head: 9f7dd1d9403799f8a7c77a155d96aad28be1ec1f
merged_by: keenan
merged_at: 2026-12-30T19:47:12Z
---
Resolves issue #698.

## Summary

- Accepts full commit SHAs, `refs/heads/<branch>`, `refs/tags/<tag>`, and bare branch/tag names for `uses:` and cross-repo `image-file.ref`.
- Resolves mutable refs once at queue time to a full commit; annotated tags peel to their commit. Bare names matching both a branch and tag fail as ambiguous.
- Pins both the requested ref and resolved commit in workflow jobs, queued runs, attempts, leases, and runner records. Moving a branch or tag after queueing cannot change an already-queued run.
- Keeps queued/lease provenance validation pinned to immutable commit SHAs, while validating requested refs separately.
- Preserves existing SSH verbs and adds pinned response verbs so `vole workflow check` and local runs resolve mutable refs through the instance.
- Updates setup logs, run pages, `vole run show`, and local workflow-run output to show `requested (resolved <sha>)` when applicable.
- Updates workflow/runner/factory docs and adds unit, database, resolver, and end-to-end tests.

## Validation

- `go test ./ci/... ./client/...`
- `go vet ./ci/... ./client/...`
- `gofmt -l ci/library.go client/image.go`
