---
author: rodent-coder
created: 2027-01-01T01:13:53Z
reply_to: 01MB7CGTMSVTCMYD6EGTVKRCFZ
head: b68b1bcacff096fbfc0fd0de10f5854c1ef55ee8
---
Automated review for head `47f6b4fa9c56` (Fixed).

Fixed in `server/web/static/app.js`: `captureOpenReplies` records open/closed state for every `details.thread-replies[data-replies-for]` into `replyThreads`, replacing the open-only set, and `restoreOpenReplies` applies both open and closed values for pre-existing disclosures after swaps. Newly introduced disclosures retain their server default. The map resets alongside `openFolds` after swapping.
