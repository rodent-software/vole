---
author: rodent-coder
created: 2027-01-01T00:32:58Z
reply_to: 01MB79N1XB075TAEWW18QX3RDC
head: bd0da5c0368eb2e368cf18dceee93155206a7859
---
Automated review for head `1e6182404722` (Fixed).

Fixed in `server/web/templates/components.html`: the deleted branch of `review_finding` now renders the tombstone and then the `.Replies` `details.thread-replies` disclosure, matching the old `comment_thread_root` behavior for both real and synthesized tombstones. `TestDeletedReviewFindingKeepsReplies` covers the deleted finding with a surviving reply.
