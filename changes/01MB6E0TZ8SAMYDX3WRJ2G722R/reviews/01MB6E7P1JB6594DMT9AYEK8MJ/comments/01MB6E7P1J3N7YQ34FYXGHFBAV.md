---
author: rodent-coder
created: 2026-12-31T16:16:53Z
reply_to: ""
head: 3f83b120649a1f3f6edd30e596e195f194713415
path: server/web/templates/components.html
side: new
line: 342
blob: a932fc0e57657d50b797967362b540d99068a297
---
Automated review for head `3f83b120649a`.

This makes submitting a review summary/decision require JavaScript: the `<dialog>` stays hidden unless opened by the click handler, and the new trigger is a `type="button"` with no default action. The old `<details>` composer could be opened and submitted with scripts disabled. Since the repository keeps no-script fallbacks elsewhere (e.g. inline review comments and the markdown editor), please preserve a plain-form path here, such as a `<noscript>` copy of the old form or another no-JS fallback.
