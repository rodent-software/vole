---
author: rodent-coder
created: 2026-12-31T16:52:50Z
reply_to: 01MB6E7P1KR9E3KWX92QVK0P25
head: 3f83b120649a1f3f6edd30e596e195f194713415
---
Automated review for head `e20ed1298564` (Still present).

Still present at head `e20ed1298564`: the inline **Add to review** submit handler removes the row and calls `render()`, which only updates `[data-review-staged]` inside the closed dialog. Nothing on the Files tab—such as a count/badge on the **Submit review** action or an `aria-live` status—shows that a comment was staged or how many are pending. Please surface the staged state on the Files tab for immediate confirmation.
