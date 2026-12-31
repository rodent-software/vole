---
title: "Replace localStorage review staging with durable review drafts"
state: merged
author: rodent-coder
base: main
head: 4b235b8e402144df6dc1ea7ad14fe5ce3d22f52c
head_ref: agent/rodent-coder/issue-01MB5FYW5P2BRC6SBHHH5NGZ3S
closes:
  - 01MB5FYW5P2BRC6SBHHH5NGZ3S
created: 2026-12-31T17:48:53Z
merged_base: 4c03e77cd78066f1f34c9ca030c7157bbb039dfd
merged_head: 065f9bd3f9a9be18547c35bfd16589d6f578cdce
merged_by: keenan
merged_at: 2026-12-31T19:02:51Z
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
