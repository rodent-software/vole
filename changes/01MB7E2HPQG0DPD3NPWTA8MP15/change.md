---
title: "Simplify review submission and clarify actionable review threads"
state: merged
author: keenan
base: main
head: b9ff81069921469e16c18e69884f37f17e786360
head_ref: simplify-review-flow
created: 2027-01-01T01:33:19Z
merged_base: e7b3d1a5325bf4aa8d0035d1f5ee49ffbb1fc0fe
merged_head: 26752158c37969afcaae0b4a22a7c21ed8bf54fc
merged_by: keenan
merged_at: 2027-01-01T02:11:42Z
---
## Summary

- Route web review submission through the server-side draft only, removing the legacy browser-only `comments` JSON and single-comment fallback paths.
- Consolidate draft record loading/rendering in `metadata/review_draft.go`.
- Simplify the review modal: one header, clear base/head target, saved status, decision guidance, and disabled submission for stale drafts.
- Treat only top-level, non-deleted comments from a `changes_requested` review as actionable review threads/findings. Comments on `commented` or `approved` reviews remain informational and do not block merging.
- Keep review-thread resolution at the thread-root level; replies remain non-resolvable.
- Update `vole change threads`, web copy, docs, and tests to match the clarified model.

## Verification

- `CGO_ENABLED=0 go test ./metadata ./client ./server/web ./server ./forge/landing ./forge/index ./server/hook`
- `CGO_ENABLED=0 go run ./cmd/vole workflow check`
- `git diff --check`
