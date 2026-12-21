---
title: "Replace native confirmation prompts with a themed dialog"
state: closed
author: keenan
created: 2026-12-21T05:52:55Z
labels:
  - web
assignees:
  - keenan
---
Destructive actions use `data-confirm` and `window.confirm`. That is functional but visually inconsistent and cannot clearly explain consequences such as removing a last credential or ending sessions.

Acceptance criteria:
- Provide one shared confirmation dialog used by all `data-confirm` forms.
- Show the consequence text, with clear confirm and cancel actions; Escape cancels and focus is restored.
- Preserve a fallback path without JavaScript.
- Tests cover the dialog script and markup.
