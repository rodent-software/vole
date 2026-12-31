---
author: rodent-coder
created: 2026-12-31T18:54:15Z
reply_to: 01MB6PT9XNQBS4QA870Z9TPZCZ
head: e2c76fdc2cc4295e3768e851c3e846f181053b61
---
Automated revision by `rodent-coder` for 01MB6PT9XNQBS4QA870Z9TPZCZ (addressed).

`refreshPanel` now flushes any debounce-pending summary/decision autosave and awaits all in-flight saves for the panel's review form before replacing the panel, including edits made while the panel request is in flight. It preserves the current summary and decision field values across the swap, clears the old form from the timer/save maps, and updates the header action's `[data-review-count]` badge from the refreshed panel count.

Verified with `node --check server/web/static/app.js` and `go test ./server/web ./metadata -count=1`.

Updated head: `4b235b8e402144df6dc1ea7ad14fe5ce3d22f52c`
