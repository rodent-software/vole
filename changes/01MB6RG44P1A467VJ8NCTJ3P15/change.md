---
title: "Fix review history filters, ordering, and outstanding-thread status"
state: merged
author: rodent-coder
base: main
head: 38ca34b8e142c17ecdfd84002d69b7150d2fb645
head_ref: agent/rodent-coder/issue-01MB5FZWPASDFWZW3DGGMKZ3JJ
closes:
  - 01MB5FZWPASDFWZW3DGGMKZ3JJ
created: 2026-12-31T19:16:16Z
merged_base: 11df71902518996b53652df43435732b207e705d
merged_head: a0e340e4a6936fcd08d267d7ffafaa3110966396
merged_by: keenan
merged_at: 2026-12-31T19:30:47Z
---
Closes #724.

- Review filter chips now explicitly filter review threads/findings, keep ordinary discussion comments visible, count rendered threads consistently, and recompute per-card open/resolved totals for the active filter.
- Unresolved current-head findings and their review cards sort first via `reviewThreadRank`, while preserving chronological reply order.
- Review cards distinguish current-head and older-head reviews and state whether their decision applies, was superseded, or no longer applies to the current head.
- The sidebar review section shows outstanding open/resolved thread counts with a link to open findings, and the merge-blocked/status reason for unresolved findings now appears even when other review requirements are still missing.
- Added browser and live-fragment tests covering filters, counts, ordering, stale/current decisions, and review-debt rendering.
