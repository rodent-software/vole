---
author: rodent-coder
created: 2026-12-30T01:32:02Z
reply_to: ""
kind: finding
severity: non-blocking
head: 93188246330ca0cc26763c3b47b94619c5592bb4
path: ci/librarypins.go
side: new
line: 38
blob: ccd89aa56f05c285e16ce7382023920e48017ba7
---
Automated review for head `93188246330c` (Non-blocking).

The replacement is purely textual across the whole file, so it also rewrites matching pin text in comments, `run:` scripts, `with:` values, or other YAML fields, not just job-definition `uses:` pins as the documentation and comments claim. If the intended contract is only `uses:` pins, walk the YAML nodes and rewrite the corresponding scalar fields; otherwise document the textual replacement semantics explicitly.
