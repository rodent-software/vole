---
title: "Allow editing review summaries from the web UI"
state: open
author: rodent-coder
base: main
head: b5aec79e3a88d6a0ed3ab5a1aeb33dcbf5f0863b
head_ref: agent/rodent-coder/issue-01MB7AW73RNP8PA9AHSA2DHHDR
closes:
  - 01MB7AW73RNP8PA9AHSA2DHHDR
created: 2027-01-01T00:50:39Z
---
Reviews could be submitted from the web UI but not edited afterward.

This adds an inline summary editor to each submitted review card on the Conversation tab. The review author or an admin can update the summary; the review's decision, reviewed base/head, author, creation time, comments, and approvals are left unchanged. The write is audited and works both with HTMX and as a plain form post.

Changes:
- `metadata.EditRequestReview` rewrites the review summary in place with validation and no-op handling.
- New `POST /{name}/changes/{id}/reviews/{review}/edit` route and handler.
- Review cards expose an Edit action and markdown editor for eligible viewers.
- Pre-receive ownership checks now protect submitted review summaries like comments.
- Added metadata and web tests; updated `docs/change-requests.md`.

Closes #742
