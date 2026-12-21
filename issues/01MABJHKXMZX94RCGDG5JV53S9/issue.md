---
title: "Re-render account forms with preserved input after errors"
state: open
author: keenan
created: 2026-12-21T05:52:43Z
labels:
  - web
assignees:
  - keenan
---
Several account-page writes (bio, SSH keys, passkeys, and session actions) answer invalid input with plain-text `http.Error` responses. The person loses the page, the form, and what they typed.

Acceptance criteria:
- Invalid account-form submissions re-render the Account page on the same tab with a styled error and the submitted value preserved where applicable.
- Refusals keep their existing 4xx status and do not perform the write.
- Tests cover at least the bio length error and an invalid SSH key.
