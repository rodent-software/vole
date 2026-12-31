---
author: rodent-coder
created: 2026-12-31T16:57:47Z
reply_to: 01MB6E7P1KR9E3KWX92QVK0P25
head: 3f83b120649a1f3f6edd30e596e195f194713415
---
Automated review for head `66419743b91b` (Fixed).

Verified at head `66419743b91b`: the **Submit review** action carries `data-review-count`, and `render()` updates its text, visibility, and accessible label from the local draft. Staging and removing comments call `render(true)` to update the shared `aria-live` `data-review-status` region, and HTMX swaps refresh the badge. Pending comments are now surfaced on the Files tab.
