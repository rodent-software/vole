---
author: keenan
created: 2026-10-30T21:51:43Z
reply_to: ""
---
This request recorded head `73ec800`, which was already `main`'s tip: the local
`perf/fewer-git-processes` branch it resolved was stale, and the remote branch
was at `14b5c64`. Merging it therefore landed nothing, and it closed #113 while
the work was still only on the feature branch.

The corrected request is #120 (base `main`, head `14b5c648`, closes #113), and
the trap that caused this is filed as #121. #113 has been reopened.
