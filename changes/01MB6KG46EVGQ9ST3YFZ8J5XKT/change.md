---
title: "Replace localStorage review staging with durable review drafts"
state: open
author: rodent-coder
base: main
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
head_ref: agent/rodent-coder/issue-01MB5FYW5P2BRC6SBHHH5NGZ3S
closes:
  - 01MB5FYW5P2BRC6SBHHH5NGZ3S
created: 2026-12-31T17:48:53Z
---
Implements #721.

## Summary
- Persist review drafts server-side on the metadata branch per request/account, including summary, decision, staged inline comments, and staged attachments.
- Add a visible Review draft panel on all change tabs with staged count, Markdown summary editor/preview, edit/remove controls, and attachment previews.
- Detect moved heads and require explicit retarget or discard before adding to or submitting a stale draft.
- Make inline comment staging work without JavaScript (Add to review now truly stages), while keeping legacy direct `/review` single-comment compatibility.
- Submit the whole draft atomically as one review and delete the draft in the same metadata commit.
- Add coverage for persistence, second-session access, head moves, attachments, validation failures, and no-script staging.

## Checks
- `go test ./server/web ./metadata ./server/hook ./forge/index -count=1`
- `go vet ./metadata ./server/web ./server/hook ./server`
- Targeted existing browser integration tests for inline review attachments and Markdown editors.
