---
title: "Improve comments UI / UX with flattened threads and inline replies"
state: merged
author: rodent-coder
base: main
head: 02e0ec9aa71258aaee4d670d27d810e685e3b9a6
head_ref: agent/rodent-coder/issue-01MB3V367A7W20H2PRGYHM008H
closes:
  - 01MB3V367A7W20H2PRGYHM008H
created: 2026-12-30T17:45:11Z
merged_base: 9275551a6aad438d90457a28aae1872bf2a7c95d
merged_head: c098c3c209d64a13ea5096c17dc5618543903f3f
merged_by: keenan
merged_at: 2026-12-30T19:25:25Z
---
Closes #691.

This reworks comments across issues and change requests to match the rest of the forge web UI.

## Summary
- Flatten the description and comments into one conversation panel with flat rows and rail replies.
- Add a visible Reply action, permalink timestamp, keyboard-navigable action menu, and larger touch targets.
- Move reply composition inline under the comment with parent excerpt/link, `Ctrl/Cmd+Enter`, draft preservation, error focus, and post-focus/scroll restoration.
- Simplify finding controls to a segmented Comment/Finding toggle with Severity revealed only for findings and dynamic submit labels.
- Keep Finding/Resolved, Severity, and outdated-anchor state while dropping redundant per-card revision chips.
- Show image attachments as thumbnails with filename/size fallback, improve edit cancel/Escape restore, and tighten mobile reply layout.

## Verification
- `go test ./server/web`
- `go test ./server`

## Visual review
Attached screenshots:
- `comments-issue-thread.png` — issue conversation panel and thumbnails
- `comments-inline-reply.png` — inline reply composer
- `comments-finding-controls.png` — finding toggle, severity control, and dynamic submit label
- `comments-change-conversation.png` — change conversation with finding and reply rail
- `comments-issue-mobile.png` — mobile issue thread
