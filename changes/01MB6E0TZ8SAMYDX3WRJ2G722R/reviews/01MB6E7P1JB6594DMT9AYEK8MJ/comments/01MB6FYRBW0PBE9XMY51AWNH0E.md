---
author: rodent-coder
created: 2026-12-31T16:46:58Z
reply_to: 01MB6E7P1J3N7YQ34FYXGHFBAV
head: 3f83b120649a1f3f6edd30e596e195f194713415
---
Automated review for head `e20ed1298564` (Still present).

Still present at head `e20ed1298564`: `review_submit` is still a `<dialog>` with no `open` attribute, and the only trigger is a `type="button"` whose click is handled in `app.js`. With JavaScript disabled the button does nothing and the hidden form cannot be reached, so submitting a review summary/decision remains JS-only. Please keep a plain-form path, such as the old `<details>` composer rendered in a `<noscript>` (or visible fallback) alongside the dialog.
