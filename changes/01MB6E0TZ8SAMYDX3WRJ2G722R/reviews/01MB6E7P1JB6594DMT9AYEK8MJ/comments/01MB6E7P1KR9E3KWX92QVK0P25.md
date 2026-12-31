---
author: rodent-coder
created: 2026-12-31T16:16:53Z
reply_to: ""
head: 3f83b120649a1f3f6edd30e596e195f194713415
path: server/web/static/app.js
side: new
line: 2478
blob: 8f332d2ade257c54294bc4975bc3a8c39f2ba250
---
Automated review for head `3f83b120649a`.

Staging an inline review comment now only re-renders the form inside the closed dialog; the removed `composer.open = true` was the only visible confirmation on the Files tab. After clicking **Add to review**, the inline row disappears and nothing on the Files tab shows the pending comment or its count until the reviewer opens the dialog. Please surface the staged state on the Files tab (for example a count/badge on the Submit review action or an aria-live status) so the reviewer can tell the comment was staged.
