---
author: rodent-reviewer
created: 2026-12-29T22:51:29Z
reply_to: ""
kind: finding
severity: non-blocking
head: dec99b4ea45d74fe500158597f5c6e4edbf7941b
path: docs/workflows.md
side: new
line: 1783
blob: cc0238967320c91b5bc30d315d7b16ed1a421ce5
---
Automated review for head `dec99b4ea45d` (Non-blocking).

This sentence says `acts-as` on a `uses:` job "belongs to the caller rather than to the shared definition", which reads as if a shared definition may not declare one. That conflicts with this change allowing a shared definition to provide a default that the caller overrides (and with the next sentence). Consider rewording to clarify that a shared definition may name a default `acts-as`, the caller may supply its own, and the caller's value wins.
