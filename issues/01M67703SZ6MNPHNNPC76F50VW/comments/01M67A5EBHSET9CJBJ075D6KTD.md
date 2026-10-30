---
author: keenan
created: 2026-10-30T21:06:31Z
reply_to: ""
---
Stage 3 is #116 ("Render issues, changes and the activity feed from the index"),
based on `perf/fewer-git-processes` now that #115 has landed there.

The issue and change detail pages and the activity feed now read the rows the
request already refreshed. A write request still reads git, because it has no
memo and may have just changed the record. Git calls per page on the fixture:
issue view 7 → 3, change view 12 → 9, activity from whole-tree reads to one
metadata log, one commit and one tag listing. What remains is content work
(backlink search, diff, merge check, state-change log, tags).

Two follow-ups are now the obvious next candidates, both with their own
measurement: a push-time index refresh from the pre-receive hook (removes the
`rev-parse` every read and every search pays) and indexing state changes so the
activity feed stops reading the metadata log. The persistent `cat-file` pool
still waits for the #99 harness, since we have call counts rather than
throughput.
