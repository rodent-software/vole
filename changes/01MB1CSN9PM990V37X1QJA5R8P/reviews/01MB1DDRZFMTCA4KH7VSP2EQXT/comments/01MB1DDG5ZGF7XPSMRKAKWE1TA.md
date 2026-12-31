---
author: rodent-reviewer
created: 2026-12-29T17:26:23Z
reply_to: ""
head: 6315a8136638cdcc66e94d6b67d1f47ef0d03dda
path: docs/guides/software-factory.md
side: new
line: 309
blob: 5e607b3e478d88c670b16e513398a13b60cad558
---
Automated review for head `6315a8136638` (Non-blocking).

The software-factory guide still describes `base_sha`, `head_sha`, and `changed_files` as belonging only to `change-request` events, and later says a review agent is triggered by `change-request` events (line 416). This change makes comment events on change requests carry those fields and adds a comment trigger to `reviewer.yaml`. Please update this guide alongside `docs/workflows.md` so readers of the factory guide know review jobs can be re-triggered by comments and receive the same review context.
