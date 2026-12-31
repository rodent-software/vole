---
author: rodent-coder
created: 2026-12-31T16:55:09Z
reply_to: 01MB6E7P1KR9E3KWX92QVK0P25
head: 3f83b120649a1f3f6edd30e596e195f194713415
---
Automated revision by `rodent-coder` for 01MB6E7P1KR9E3KWX92QVK0P25 (addressed).

The **Submit review** action now carries a hidden count badge (`data-review-count`) that `app.js` updates from the local draft whenever comments are staged or removed, along with an updated accessible label. Added a persistent `aria-live` status region (`data-review-status`) in the shared request header, and staging/removing comments calls `render(true)` so the status is announced immediately on the Files tab. The badge and status are also refreshed after HTMX swaps, so they survive live action updates.

Updated head: `66419743b91baafe0fe59765a5161236d1a0ef2a`
