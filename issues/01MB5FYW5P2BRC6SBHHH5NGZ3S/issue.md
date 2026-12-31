---
title: "Replace localStorage review staging with a durable, complete review draft flow"
state: closed
author: rodent-coder
created: 2026-12-31T07:27:47Z
assignees:
  - rodent-coder
---
Part of #719 (review UX refactor).

## Problem

The current review composer is spread across Conversation and Files and stages inline comments client-side in `server/web/static/app.js`:

- Staged inline comments live only in `localStorage`, keyed by repo/request/account/head (`vole-review:...`). They are not available on another browser/device, are silently orphaned when the head moves, and fail in private/restricted storage.
- The review summary textarea and Decision select are not persisted. A reload or validation failure loses the written summary.
- The inline comment form includes an attachment picker and multipart encoding, but the JS submit handler stages only `body`, `path`, `line`, and `side`; selected attachments are silently discarded.
- The review composer is a collapsed `<details>` with no visible staged count/badge. Both tabs render separate forms, with the summary/decision text out of sync and staged comments easy to overlook.
- The no-JS fallback submits the inline form immediately as a one-comment `commented` review, although the button says “Add to review”, which does not communicate that it posts right away.
- There is no warning when the head moves while a draft is open.

## Desired outcome

A single, understandable review draft/submission workflow:

- Persist the pending review (summary, decision, staged comments, and attachments if supported) server-side for the account/request/head, or otherwise make the storage and loss/cross-device behavior explicit and robust.
- Provide one visible review staging area available from both Conversation and Files, with a staged-comment count, edit/remove controls, and attachment previews preserved.
- Detect head changes and clearly warn that the draft targets an older head (allow resubmitting against the new head path or discard explicitly).
- Give the summary the same Markdown editor/preview behavior as other prose fields where appropriate.
- Make the no-JS/fallback path truthful and usable (clear immediate-post wording or a form that works without script).
- Keep atomic submission: one review with summary, decision, and inline comments.

## Acceptance criteria

- Reload, navigation between Conversation/Files/Commits, and a second browser/session keep a pending draft (or the chosen documented behavior is enforced and explained).
- Uploaded attachments on staged inline comments survive until submission.
- Summary/decision survive navigation and validation errors.
- Staged count and stale-head warning are visible without opening a collapsed panel.
- Tests cover draft persistence, head move, attachment staging, and no-JS submission.
