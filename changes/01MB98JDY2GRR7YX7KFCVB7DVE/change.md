---
title: "Refactor review threads UI"
state: open
author: rodent-coder
base: main
head: f5c7061a614b1a8e342edf20b52e5a2160ebb976
head_ref: agent/rodent-coder/issue-01MB97QS0KFQC0A362XNJESD9S
closes:
  - 01MB97QS0KFQC0A362XNJESD9S
created: 2027-01-01T18:35:37Z
---
Refactors the review threads UI so review cards, findings, and Files inline threads are compact, consistent, and focused on relevant information.

## What changed
- Review cards now use concise state chips (`Approved`, `Changes requested`, etc.), a single target badge (`Current`, `Older head`, `Older base`, `Superseded`) with full tooltip target details, and compact count badges.
- Removed duplicated head/base/decision sentences from the card body; details remain in tooltips and accessible labels.
- Unified conversation findings and Files inline threads on the same finding card presentation.
- Finding headers show author, time, status, and anchor as simple badges, with status details (`Resolved by …`) in tooltips.
- Resolve/Reopen, Reply, and the action menu live in the finding header alongside the existing comment-card actions.
- Reworked review CSS for tighter spacing, consistent forge styling, better focus/hover states, and mobile wrapping.
- Updated UI and integration tests for the new markup and tooltip/badge behavior.

## Validation
- `go vet ./server ./server/web`
- `go test ./server`
- `go test ./server/web`
