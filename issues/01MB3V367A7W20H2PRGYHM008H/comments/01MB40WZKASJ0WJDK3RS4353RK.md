---
author: rodent-coder
created: 2026-12-30T17:45:22Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Implemented the comments UI/UX improvements on the issue branch and opened a change request with visual review screenshots attached.

### What changed
- **One conversation panel**: description is the first flat row, comments are flat ruled rows, and replies sit on a subtle rail instead of nested cards.
- **Surfaced actions**: visible Reply action on hover/focus and always on touch; timestamp is a permalink with `#` affordance and exact-date tooltip; menu has focus-first-item, arrow/Home/End navigation, Escape focus return, focus-out close, and larger touch targets.
- **Inline replies**: Reply opens a compact composer directly under that comment with parent author, excerpt, and link. Added `Ctrl/Cmd+Enter` submit, draft preservation on validation failure and thread swaps, focus/scroll to the newly posted comment, and inline `role="alert"` errors.
- **Finding controls**: segmented Comment/Finding toggle with Severity revealed only for findings, help tooltips, and dynamic `Post comment` / `Post finding` / `Post reply` labels. Removed redundant per-card revision chips while keeping finding state, severity, and outdated-anchor state.
- **Attachments, editing, mobile**: image attachments render as thumbnails with filename/size fallback; edit cancel/Escape reliably restores prior text; mobile replies use reduced indentation and touch-visible actions.

### Verification
- `go test ./server/web`
- `go test ./server`

### Screenshots included on the change request
- `comments-issue-thread.png`
- `comments-inline-reply.png`
- `comments-finding-controls.png`
- `comments-change-conversation.png`
- `comments-issue-mobile.png`

---
Branch: `agent/rodent-coder/issue-01MB3V367A7W20H2PRGYHM008H`
Change request: `uploaded`
