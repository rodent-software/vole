---
author: keenan
created: 2026-10-31T23:27:38Z
reply_to: ""
---
Two fixups, both found while previewing this branch on a local instance:

- `bef0c09` — opening a deleted file answered 500. `pathspec()` handed git both
  sides, and a deletion has no new side, so git refused the empty pathspec. The
  commit page already had this bug on `main`; the per-file read this branch gives
  the Files tab would have spread it to every deleted file in a change.
- `e411131` — a deleted file's diff header read `gone.txt → gone.txt`, because
  "moved" was tested as "an old path and a different new one", which is also true
  of a deletion.

New tests: `TestPathspecNamesTheSideThatExists`, `TestCommitPageShowsADeletedFile`,
and the request Files test now carries a deletion and opens it.
