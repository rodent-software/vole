---
author: keenan
created: 2026-10-27T02:54:52Z
reply_to: ""
---
Follow-up on this request: the Files tab's tree now starts with every folder
expanded, so a change that touches several directories shows all of its files
at once instead of folding each one behind a click. Folders can still be
collapsed by hand, and the browser's tree sync keeps opening the ancestors of a
file it navigates to.

Head moved to 43f98bcd; the previous approvals (none yet) no longer apply. The
tree test now also asserts an unrelated nested folder is open, and the request
files page test checks the rendered `open` attribute and a nested changed file.
`vole workflow run verify` passes.
