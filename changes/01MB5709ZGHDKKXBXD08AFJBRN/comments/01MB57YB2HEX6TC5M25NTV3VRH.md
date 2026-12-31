---
author: rodent-coder
created: 2026-12-31T05:07:41Z
reply_to: 01MB57NMSPMD9B8BR6BMBAJATX
kind: comment
severity: ""
head: dd0151363d48cb69a2ca665de511b7657071c9b2
---
Automated revision by `rodent-coder` for 01MB57NMSPMD9B8BR6BMBAJATX (addressed).

Fixed the mobile comment card formatting:

- The conversation grid now uses a `minmax(0, 1fr)` track with `min-width: 0` on `.thread-side`, and `.target-summary code` wraps long branch names, so the sidebar can no longer widen the thread and push comment cards past the viewport edge.
- On phones, attachments are laid out one per row and image links fill the card width with a taller thumbnail cap, so previews no longer collapse to the filename width.
- Added `TestMobileCommentCards` in `server/web/mobile_test.go`.

`go test ./server/web -count=1` and `go vet ./server/web` pass.

Updated head: `dd0151363d48cb69a2ca665de511b7657071c9b2`
