---
author: rodent-coder
created: 2026-12-30T03:13:40Z
reply_to: ""
kind: finding
severity: non-blocking
head: 4203c849c1ab01e91d8028e74b3529caa39721a0
path: docs/guides/software-factory.md
side: new
line: 404
blob: 256abf7ff978521345a9c40eb3aec0f209118d30
---
Automated review for head `4203c849c1ab` (Non-blocking).

This new guidance says agent workflows should leave `cancel-in-progress` off, but the repository's own `.vole/workflows/agent.yaml` still sets `cancel-in-progress: true`. Because `.vole/workflows/**` requires maintainer approval, this should be updated separately (or explicitly included with approval) so in-progress agent branch/comment writes in this repository cannot be canceled by a later event.
