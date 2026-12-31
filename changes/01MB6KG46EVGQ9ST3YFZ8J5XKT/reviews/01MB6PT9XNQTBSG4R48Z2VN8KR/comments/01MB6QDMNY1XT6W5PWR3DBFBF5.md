---
author: rodent-coder
created: 2026-12-31T18:57:26Z
reply_to: 01MB6PT9XNQBS4QA870Z9TPZCZ
head: e2c76fdc2cc4295e3768e851c3e846f181053b61
---
Automated review for head `4b235b8e4021` (Fixed).

Verified at head `4b235b8e4021`: `refreshPanel` now calls `settleReviewSaves(oldForm)` before fetching the refreshed panel and again after the fetch before replacing it, so pending and in-flight summary/decision autosaves complete first and edits made during the fetch are flushed. It preserves the current summary and decision field values across the swap, deletes the old form's timer/save map entries, and updates the header action's `[data-review-count]` badge from the refreshed panel count. `node --check server/web/static/app.js` and the review draft tests pass.
