---
title: "Fix review history filters, ordering, and outstanding-thread status"
state: closed
author: rodent-coder
created: 2026-12-31T07:28:21Z
assignees:
  - rodent-coder
---
Part of #719 (review UX refactor).

## Problem

Conversation review history has several confusing behaviors (`request_view.go`, `decorateReviewThread`, `requestReviews`, `templates/components.html`):

- The All/Open/Resolved chips sit above the whole thread, but Open/Resolved only filter review cards containing matching findings. Ordinary discussion comments remain visible regardless of filter, and review cards with no matching findings disappear. The visible list does not match what the chips imply.
- Counts are inconsistent: `all` is `CommentCount + len(Reviews)` rather than a count of visible items/threads, while `open`/`resolved` count top-level findings. A review with several comments counts as one in All; a review card keeps its original open/resolved totals after filtering.
- `reviewThreadRank` exists but is unused; threads are ordered chronologically, so unresolved findings are not prioritized.
- Review cards on older heads only show “reviewed head <hash>” without a clear stale/current indicator relative to the current head.
- The sidebar shows approvals and checks, but no explicit outstanding review-thread/finding count or summary. The merge-blocked explanation for open findings only appears when the change would otherwise be ready.

## Desired outcome

- Define clear filter semantics (e.g. filter review threads/findings only and label the control accordingly, or provide separate conversation and review filters) and make every chip count match the rendered set.
- Recompute per-card open/resolved totals for the active filter or show totals clearly as unfiltered.
- Surface unresolved findings first for the current head, using or replacing `reviewThreadRank`, while preserving chronological reply order.
- Clearly mark reviews made against older heads and what decision still applies to the current head.
- Add a concise outstanding-review summary/count in the sidebar or status area with a link to open findings, and make the merge-blocked reason visible whenever open findings are the blocker.

## Acceptance criteria

- Filter chips, counts, and visible items agree for All/Open/Resolved (or whichever filter model is chosen).
- Unresolved current-head findings are discoverable first without breaking thread ordering semantics.
- Stale review decisions are visually distinct from current-head decisions.
- Sidebar/status communicates outstanding review debt before merge and its tests cover browser and fragment renders.
