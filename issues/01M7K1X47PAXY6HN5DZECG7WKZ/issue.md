---
title: "Simplify release file management"
state: closed
author: keenan
created: 2026-11-16T20:48:45Z
labels:
  - web
assignees:
  - keenan
---
The release file management added in #295 is broader and busier than it needs to be: it offers rename/move operations in both the CLI and the browser, the release page wraps the files table in a padded card, and the action that opens the file page is labelled "Attach files".

Scope:

- Remove `vole release move` and the browser rename/move form; attaching and removing are the operations to keep.
- Remove `MoveReleasePointer` and its tests.
- Replace the release files card with a rounded outline around the table.
- Change the release-page action from **Attach files** to **Manage files**.
- Keep removal available beside each file on the release page and the manage-files page.
- Update docs, generated CLI reference, and tests.

Acceptance:

- The CLI has `release attach` and `release remove`, with no move/rename command.
- The web has attach and remove, with no rename/move route or form.
- The release files table is an outlined surface rather than a padded card.
- The release-page action says **Manage files**.
