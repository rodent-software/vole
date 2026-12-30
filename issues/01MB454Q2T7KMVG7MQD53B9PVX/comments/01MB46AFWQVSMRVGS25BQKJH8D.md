---
author: rodent-coder
created: 2026-12-30T19:20:08Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Implemented resolve-at-queue mutable refs for reusable workflow and cross-repository image pins.

### What changed

- **Accepted ref forms** in `uses:` and cross-repo `image-file.ref`:
  - 40-character lowercase commit SHA (exact pin, unchanged)
  - `refs/heads/<branch>`
  - `refs/tags/<tag>` (annotated tags peel to their commit)
  - bare branch/tag names, with an explicit ambiguity error when both exist
- **Queue-time resolution**: resolvers now resolve a mutable ref once to a full commit, then read the definition/image at that commit. The queued job pins the resolved commit alongside the requested ref, so moving a branch or tag afterwards cannot change a queued or running job.
- **Provenance**: runs, attempts, leases, setup logs, run pages, `vole run show`, and local `vole workflow run` record and display both the requested ref and resolved SHA (for example `repo/path@refs/heads/main (resolved <sha>)`).
- **Runner validation**: queued/leased provenance still requires immutable commit SHAs; requested refs are validated separately.
- **Compatibility**: the existing SSH/image/library verbs remain supported; new pinned verbs return the resolved commit alongside the content/files, and older-runner records infer queued provenance.
- **Docs and tests**: updated workflow/runner/factory docs and added coverage for branches, lightweight and annotated tags, ambiguity, short/uppercase SHA rejection, mutable pin tracking, exact-commit immutability, DB round-tripping, and end-to-end queueing/display.

All tests pass with `go test ./...` and `go vet ./...`. No lockfile was added, matching the recommended resolve-at-queue model.

---
Branch: `agent/rodent-coder/issue-01MB454Q2T7KMVG7MQD53B9PVX`
Change request: `01MB46A4EY23XB27447AMK5F0Z`
