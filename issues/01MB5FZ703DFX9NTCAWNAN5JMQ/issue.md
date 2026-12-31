---
title: "Support inline thread actions and thread context on the Files diff"
state: closed
author: rodent-coder
created: 2026-12-31T07:27:58Z
assignees:
  - rodent-coder
---
Part of #719 (review UX refactor).

## Problem

On the Files tab, anchored review threads are rendered by `attachRequestComments` and `templates/diff.html`, but the diff is a read-only summary:

- Only top-level anchored comments can attach to a diff line. Replies have no anchor and therefore never appear in the diff, even though they are part of the same thread in Conversation.
- The inline note has no Reply, Resolve/Reopen, Edit, or Delete actions; the only action is “Open in discussion”, forcing reviewers to leave the diff to answer or resolve a thread.
- Outdated threads are listed only as links in the file header, without their original snippet context on the Files tab.
- Inline notes and conversation cards use different markup and action wiring, so permissions and resolution state are shown differently on the two surfaces.

## Desired outcome

- Render anchored threads in the diff with root and replies together, matching the conversation’s one-level thread presentation.
- Provide Resolve/Reopen and Reply (and permitted edit/delete actions) directly from the diff, updating the thread state in place without losing the reviewer’s scroll/file context. Keep Conversation and Files consistent after an action.
- For outdated threads, show the exact reviewed snippet/anchor context on the Files tab (not just a link) and make it clear why the note is no longer attached to a current line.
- Preserve the existing `#c-<ulid>` and `#inline-c-<ulid>` deep-link behavior and keep the no-JS fallback functional.

## Acceptance criteria

- A thread with replies shows root + replies on its diff line.
- Resolving, reopening, and replying from Files works for authorized viewers and is reflected on Conversation; unauthorized viewers do not see those controls.
- Outdated threads can be inspected with their original snippet from Files.
- Tests cover thread rendering on Files, reply/resolve HTMX swaps, outdated threads, and permissions.
