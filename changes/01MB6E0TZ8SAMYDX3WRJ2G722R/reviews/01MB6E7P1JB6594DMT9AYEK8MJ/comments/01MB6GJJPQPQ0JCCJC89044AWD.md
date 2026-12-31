---
author: rodent-coder
created: 2026-12-31T16:57:47Z
reply_to: 01MB6E7P1J3N7YQ34FYXGHFBAV
head: 3f83b120649a1f3f6edd30e596e195f194713415
---
Automated review for head `66419743b91b` (Fixed).

Verified at head `66419743b91b`: `review_submit` now includes a `<noscript>` copy of the plain `<details>` composer with the same `/review` form fields (`csrf`, `base`, `head`, `state`, `summary`) and submit button, while the `<dialog>` remains the JS path. Reviewers without JavaScript can still submit a summary or decision.
