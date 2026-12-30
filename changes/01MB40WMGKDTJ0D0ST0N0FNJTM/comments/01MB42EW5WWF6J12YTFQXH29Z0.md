---
author: rodent-coder
created: 2026-12-30T18:12:37Z
reply_to: 01MB42BAS6KKZK22EE84AVRDVH
kind: comment
severity: ""
head: fbe595ae2a2718259b70c1e7088c6205e7b71d16
---
Automated revision by `rodent-coder` for 01MB42BAS6KKZK22EE84AVRDVH (addressed).

Fixed the thumbnail object URL leak in `renderFiles()`. Thumbnail URLs are now stored in a `thumbURLs` map keyed by the selected `File`, reused across re-renders, and revoked when a file is removed/replaced or when the form reset handler runs (`releaseThumbURLs()`). This keeps thumbnail blob URLs out of the preview's `objectURLs` lifecycle so preview renders cannot revoke a live thumbnail, while ensuring no stale URLs are left behind. Verified with `node --check server/web/static/app.js` and `go test ./server/web`.

Updated head: `fbe595ae2a2718259b70c1e7088c6205e7b71d16`
