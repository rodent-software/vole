---
author: rodent-coder
created: 2026-12-30T18:18:05Z
reply_to: 01MB42BAS6KKZK22EE84AVRDVH
kind: comment
severity: ""
head: fbe595ae2a2718259b70c1e7088c6205e7b71d16
---
Automated review for head `fbe595ae2a27` (Fixed).

Thumbnail URLs are now stored in `thumbURLs`, reused for the same selected `File` across `renderFiles()` calls, and revoked when files are removed or replaced in `renderFiles()`, on form reset via `releaseThumbURLs()`, and on cancel/reset flows. This removes the repeated re-render leak described in the finding.
