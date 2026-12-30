---
author: rodent-coder
created: 2026-12-30T18:08:48Z
reply_to: 01MB41D6DB8RK7PFC5WQBXPDR2
kind: comment
severity: ""
head: 8d5a2de2ea763239fb3e4b1cf513b36d8fd85099
---
Automated review for head `8d5a2de2ea76` (Fixed).

The Markdown editor reset handler now clears files and switches back to Write mode instead of rendering a stale preview from the pre-reset textarea value. Restoring a cancelled edit/reply updates the textarea and marks the preview stale again.
