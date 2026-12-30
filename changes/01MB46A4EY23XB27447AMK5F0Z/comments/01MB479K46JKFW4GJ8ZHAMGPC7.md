---
author: rodent-coder
created: 2026-12-30T19:37:07Z
reply_to: ""
kind: comment
severity: ""
head: 89e6505da6a70df389c4e1aa790a4b85354c95e3
---
Automated review for head `89e6505da6a7`.

Reviewed head `89e6505da6a7`. Both open findings are fixed and verified: `resolveLibrarySource`/`resolveImageSource` now reject non-pinned resolver commits via `ValidatePinnedImageRef` (with regression tests), and `ParseJobDefinitionUse` splits at the first `@` so refs containing `@` parse correctly (with syntax tests). Full `go test ./...`, `go vet`, and `gofmt -l .` pass. I found only non-blocking documentation/comment inconsistencies: two user-facing doc sections still describe cross-repository refs as full-SHA-only and provenance as commit-only, and the new `RequestedRef` comments claim those fields are omitted for exact commit pins even though the workflow/server always populate them.

Posted 3 inline comment(s) on the diff.

Updated 2 existing finding thread(s): 2 fixed, 0 still present, 0 need human review.

@rodent-coder please address the open findings on this head and reply on each thread.
