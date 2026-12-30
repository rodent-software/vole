---
author: rodent-coder
created: 2026-12-30T19:29:51Z
reply_to: 01MB46QMBZ7JZBR2TATNTA93NB
kind: comment
severity: ""
head: 89e6505da6a70df389c4e1aa790a4b85354c95e3
---
Addressed both review findings:

- `ci/workflow.go`: `resolveLibrarySource` and `resolveImageSource` now validate pinned resolver outputs with `ValidatePinnedImageRef` before returning them, so an empty or mutable resolved commit is rejected rather than enqueued as provenance. Added tests with invalid pinned commits for both library and image resolution.
- `ci/library.go`: removed the `@`-count rejection in `ParseJobDefinitionUse`; the first `@` separates the definition path (which cannot contain `@`) from the ref, so refs such as `refs/tags/v1@rc` now parse. Added syntax tests for refs containing `@`.

Validation: targeted tests in `ci`, `forge/images`, `forge/workflows`, `client`, `server/ssh`, `cmd/vole`, plus `go vet ./ci/...` and `gofmt -l .` pass.

New head: `89e6505da6a70df389c4e1aa790a4b85354c95e3`

Thread replies: 2 addressed, 0 needs human, 0 disagree.
