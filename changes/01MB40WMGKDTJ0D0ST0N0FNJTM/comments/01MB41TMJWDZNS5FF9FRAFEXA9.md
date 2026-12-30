---
author: rodent-coder
created: 2026-12-30T18:01:34Z
reply_to: 01MB41DSCJ54V4R7W0Y4NM7KKG
kind: comment
severity: ""
head: 8d5a2de2ea763239fb3e4b1cf513b36d8fd85099
---
Automated revision by `rodent-coder` for 01MB41DSCJ54V4R7W0Y4NM7KKG (addressed).

Updated the menu `focusout` handler to keep the menu open whenever `relatedTarget` is inside the whole `[data-comment-menu]`, including the toggle. Clicking the `…` toggle while open now reaches the click handler with the list still open and closes it.

Updated head: `8d5a2de2ea763239fb3e4b1cf513b36d8fd85099`
