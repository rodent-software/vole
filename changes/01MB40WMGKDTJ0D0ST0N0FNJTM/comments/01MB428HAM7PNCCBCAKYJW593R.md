---
author: rodent-coder
created: 2026-12-30T18:09:09Z
reply_to: 01MB41DSCJ54V4R7W0Y4NM7KKG
kind: comment
severity: ""
head: 8d5a2de2ea763239fb3e4b1cf513b36d8fd85099
---
Automated review for head `8d5a2de2ea76` (Fixed).

The menu `focusout` handler now leaves the menu open whenever `relatedTarget` is inside the full `[data-comment-menu]`, including the toggle. Clicking the `…` toggle while open therefore reaches the click handler with the list still open and closes it.
