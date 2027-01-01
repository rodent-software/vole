---
title: "Improve review card UI and UX"
state: open
author: rodent-coder
base: main
head: b68b1bcacff096fbfc0fd0de10f5854c1ef55ee8
head_ref: agent/rodent-coder/issue-01MB780PVR56E4VKGYE9QMQ8GYE9QMQ8KW
closes:
  - 01MB780PVR56E4VKGYE9QMQ8KW
created: 2027-01-01T00:06:37Z
---
Closes #739.

## Summary

- Made review cards collapsible `<details>` surfaces with a concise summary row (author, decision, thread counts) and head/base/decision context moved into the expanded body.
- Removed nested card styling: review findings inside a review card are flat collapsible rows, and reply threads render as flat rows on a quiet rail instead of additional nested cards.
- Added independent collapsible levels for reviews, findings, and replies; current unresolved findings and active reviews open by default, while resolved and older findings start folded.
- Tightened review metadata so heads, bases, decision applicability, and timestamps are scannable without crowding the card.
- Improved narrow-screen layout: summaries fit one line, finding anchors wrap cleanly, touch actions remain usable, and there is no horizontal overflow at 390px.
- Added regression coverage for the flat/collapsible review markup and preserved existing resolve/reply behavior.

## Verification

- `CGO_ENABLED=0 go test ./server/web`
- `CGO_ENABLED=0 go test ./server`
- `go vet ./server/web`
- Rendered the change conversation in Chromium at desktop and 390px mobile widths; desktop, collapsed, and mobile screenshots are attached to this change request.
