---
title: "Handle failed HTMX requests and manage focus after swaps"
state: closed
author: keenan
created: 2026-12-21T05:53:02Z
labels:
  - web
assignees:
  - keenan
---
Fragment requests fail silently: there is no global handling for HTMX response or network errors, and focus/announcements after swaps are inconsistent.

Acceptance criteria:
- Show an accessible error banner with a retry path when an HTMX request fails.
- Announce important swapped regions and move focus where a user action opened a form or changed a list.
- Do not leave stale controls disabled after a failed request.
- Cover the JavaScript behavior with tests.
