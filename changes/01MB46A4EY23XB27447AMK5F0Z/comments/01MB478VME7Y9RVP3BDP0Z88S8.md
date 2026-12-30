---
author: rodent-coder
created: 2026-12-30T19:36:43Z
reply_to: ""
kind: finding
severity: non-blocking
head: 89e6505da6a70df389c4e1aa790a4b85354c95e3
path: docs/workflows.md
side: new
line: 1566
blob: c150d304200e22d87b05a732530cf28011ba5216
---
Automated review for head `89e6505da6a7` (Non-blocking).

The per-field description was updated, but two other passages in this file still say cross-repository refs resolve only at a full commit SHA and record provenance only as `repo:path@commit`: lines 1604-1605 (`provenance as repo:path@commit`) and lines 2467-2469 (`resolved at its full commit SHA ... recorded with repo:path@commit provenance`). Please update them to mention mutable refs resolved to their commit and the `repo:path@ref (resolved <commit>)` provenance format.
