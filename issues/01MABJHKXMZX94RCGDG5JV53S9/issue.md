---
title: "Re-render account forms with preserved input after errors"
state: closed
author: keenan
created: 2026-12-21T05:52:43Z
labels:
  - web
assignees:
  - keenan
---
Several account-page writes (SSH keys, passkeys, and device enrollment links) answer invalid input with plain-text `http.Error` responses. The person loses the page, the form, and what they typed.

Acceptance criteria:
- Invalid account-form submissions re-render the Account page with a styled error and the submitted value preserved where applicable.
- Refusals keep their existing 4xx status and do not perform the write.
- Tests cover at least an invalid SSH key and an invalid passkey label.
