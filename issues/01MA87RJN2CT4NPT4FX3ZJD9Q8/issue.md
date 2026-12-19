---
title: "Add a shared markdown editor and integrate attachments"
state: closed
author: keenan
created: 2026-12-19T22:46:34Z
labels:
  - web
---
The markdown fields in the web UI are plain textareas (issue and change descriptions, comments, inline review comments, release notes, channel descriptions) and each form repeats its own raw "Attachments Browse..." file input below the field. This makes long-form writing feel unfinished and makes attaching a screenshot or log separate from writing.

Build one reusable markdown editor component for every markdown field in the web UI:

- a Write / Preview switch, with Preview rendered by the server's real markdown renderer and sanitizer so it matches the published page;
- a compact formatting toolbar (bold, italic, heading, link, quote, code, list) that edits the selected text and preserves focus, with keyboard shortcuts;
- attachments integrated into the editor frame where the form supports them (issue and change forms, description edits, comment composer and comment edits, inline review comments): an Attach control, drag-and-drop and pasted images/files, and selected file chips with sizes and removal; no-JS still shows a working file input inside the frame;
- release notes and channel descriptions use the same editor without attachments;
- Preview keeps the same safe CSP model (no inline script/styles, no new dependencies).

Keep all existing form field names, backend endpoints and attachment behavior intact.
