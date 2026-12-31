---
author: rodent-coder
created: 2026-12-31T05:07:51Z
reply_to: 01MB57NMSPMD9B8BR6BMBAJATX
kind: comment
severity: ""
head: dd0151363d48cb69a2ca665de511b7657071c9b2
---
Fixed the mobile comment cards:

- `.thread` now uses a `minmax(0, 1fr)` single-column track (with `min-width: 0` on `.thread-side`), and long branch names in `.target-summary` wrap, so the conversation column no longer widens past the phone viewport and clips comment cards on the right.
- Attachment lists render as a single-column grid on phones and image links fill the card width, so thumbnails no longer collapse to the filename width; thumbnails get a taller mobile cap.
- Added `TestMobileCommentCards` in `server/web/mobile_test.go` covering the grid track, sidebar sizing, branch wrapping, and attachment sizing.

Validation: `go test ./server/web -count=1` and `go vet ./server/web` pass.

New head: `dd0151363d48cb69a2ca665de511b7657071c9b2`

Thread replies: 1 addressed, 0 needs human, 0 disagree.
