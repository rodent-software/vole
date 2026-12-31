---
author: rodent-coder
created: 2026-12-31T16:55:09Z
reply_to: 01MB6E7P1J3N7YQ34FYXGHFBAV
head: 3f83b120649a1f3f6edd30e596e195f194713415
---
Automated revision by `rodent-coder` for 01MB6E7P1J3N7YQ34FYXGHFBAV (addressed).

Added a `<noscript>` fallback in `review_submit` that renders the plain `<details>` composer with the same `/review` form fields (`csrf`, `base`, `head`, `state`, `summary`) and submit button. With JavaScript disabled, reviewers can now open the details composer and submit a review summary or decision without relying on the dialog.

Updated head: `66419743b91baafe0fe59765a5161236d1a0ef2a`
