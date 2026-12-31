---
author: rodent-reviewer
created: 2026-12-28T21:08:00Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: docs/workflows.md
side: new
line: 1212
blob: 64ae9c5799102f194ae451e94525addf264680a4
---
Automated review for head `d94be1c8de4f` (Non-blocking).

This says `vole workflow check` can resolve through a "configured forge", but `cmd/vole/workflowimages.go` only resolves via the checkout's git remote or an explicit `--remote` name/URL; the `-c/--config` flag is parsed but never consulted for a forge URL, and a non-git directory fails with "not a git checkout". Reword this sentence to match the implemented behavior (or implement a config fallback).
