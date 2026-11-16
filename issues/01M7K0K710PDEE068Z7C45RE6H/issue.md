---
title: "Manage release files and simplify the release page"
state: closed
author: keenan
created: 2026-11-16T20:25:51Z
labels:
  - web
assignees:
  - keenan
---
The release page embeds the attach form, offers no way to rename, move, or delete attached files, and ends with commit history plus explanatory text that makes the page busier than it needs to be. The CLI also has no direct way to move or remove an attached file; it only attaches pointers.

Scope:

- Move the attach form to its own release subpage and link it from the release detail page.
- Add `vole release move` and `vole release remove` for pointer-only edits.
- Add browser move/delete forms for attached files, using the same metadata writes and channel-freeze rules as the CLI.
- Rename the release edit affordances from "Edit notes" to "Edit release" / "edit".
- Keep the release detail page to the notes, files, and source downloads: remove the card help text and the commit history.
- Update docs, generated CLI reference, and tests.

Acceptance:

- A maintainer can attach, rename/move, and delete release files from the browser.
- The CLI exposes the same move and remove operations.
- File operations refuse channeled releases, invalid paths, missing files, and file/directory conflicts.
- The release detail page shows notes, files, and source archive links without a commit list or extra explanatory copy.
