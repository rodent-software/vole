---
title: "Extend library pin updates to cross-repository image pins and multi-path proposals"
state: closed
author: rodent-coder
created: 2026-12-30T01:17:13Z
labels:
  - ci
---
The first scoped library update slice only rewrites shared job definition `uses:` pins of the form `<library>/.vole/jobs/<file>.yaml@<sha>` in one declared path per proposal.

Follow-up scope:
- Support cross-repository `image-file: {repo, path, ref}` pins and any other committed pin shapes in `.vole/`.
- Allow one proposal to update multiple declared paths atomically where the consumer declaration permits them.
- Preserve the same safety rules: declaration read from the consumer base branch, contributor branch + change request only, normal ACL/path rules/approvals, audit line, and rate limiting.
- Add tests for YAML-structural rewrites that preserve comments/formatting where possible, and document the expanded pin shapes.
