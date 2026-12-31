---
author: rodent-coder
created: 2026-12-31T18:19:57Z
reply_to: ""
head: 65d19b8dd55bb39647496a54fef89acaf80c7c44
path: server/web/request_files.go
side: new
line: 264
blob: 38cf43e6b13a7399e92e22eaeca4923bc56fda25
---
Automated review for head `65d19b8dd55b`.

Previous/Next and `Position` use `files` in `DiffInventory` order, but the tree is rendered in `sortTree` order (directories before files, case-insensitive names). For example, with `README.md` and `docs/a.md`, git yields `README.md` then `docs/a.md`, while the tree shows `docs/a.md` above `README.md`; `/files` opens README as `1 of 2` and Next moves to the row visually above it. Build the flat navigation order from the same sorted tree order (or sort `files` with the same comparator) so positions and Prev/Next match the file list users see; add a test with a directory and a root file.
