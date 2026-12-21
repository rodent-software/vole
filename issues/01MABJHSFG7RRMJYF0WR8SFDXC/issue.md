---
title: "Add Markdown preview and syntax help to prose editors"
state: open
author: keenan
created: 2026-12-21T05:52:49Z
labels:
  - web
assignees:
  - keenan
---
Issue, change-request, comment, and profile-bio editors are plain textareas. People have to guess the supported Markdown, mentions, and cross-reference syntax.

Acceptance criteria:
- Add a shared preview toggle that renders through the existing sanitized Markdown boundary, without submitting the form.
- Add a compact syntax hint covering headings, code, links, lists, mentions, and references where supported.
- Keep the editor usable without JavaScript.
- Cover the shared behavior with tests.
