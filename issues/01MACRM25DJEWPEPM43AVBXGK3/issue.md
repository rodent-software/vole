---
title: "Polish the Add credential dialog"
state: closed
author: keenan
created: 2026-12-21T16:58:09Z
labels:
  - web
assignees:
  - keenan
---
The Add credential dialog was visually inconsistent and had several rough edges:

- The header title was static, while each panel repeated its own heading and a loose Back row.
- The forms mixed nested card surfaces, cramped labels, and oversized empty error paragraphs.
- Device link results reused the input form's actions, still offered Create device link after success, cleared poorly on close/reopen, and hid the QR code on narrow screens.
- A rejected SSH key showed the same error both behind the dialog and inside it, and exposed the raw SSH parser diagnostic.

Rework the dialog around one consistent shell: header title/back/close, scrollable body, choice cards with descriptions and arrows, shared field/footer styling, a clear link-ready result state with Done, reset on close, and a clean single inline error. Keep the raw key input monospace, preserve submitted values, and keep server validation errors inside the focused dialog.
