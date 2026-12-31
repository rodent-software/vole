---
title: "Fix review thread rendering on change requests"
state: merged
author: rodent-coder
base: main
head: 61f0fc22dd86ee5f4dd75c04c8f6dd159e77b95f
head_ref: agent/rodent-coder/issue-01MB6GZBNVN4FYZ4W2FNA5SSGQ
closes:
  - 01MB6GZBNVN4FYZ4W2FNA5SSGQ
created: 2026-12-31T17:08:52Z
merged_base: a17982b13fbc91b3497b59e7a31014461060426c
merged_head: 61f0fc22dd86ee5f4dd75c04c8f6dd159e77b95f
merged_by: keenan
merged_at: 2026-12-31T17:31:52Z
---
Fixes #730.

- Add layout styling for `.review-list`, `.review-card`, and `.review-threads` so inline review threads are inset inside their review card instead of overlapping its borders, and separate multiple review cards.
- Style nested review comment cards with the raised surface used by thread replies.
- Avoid showing the empty “No comments yet.” state when the conversation has submitted reviews.
- Add a regression test for review-only conversations.
