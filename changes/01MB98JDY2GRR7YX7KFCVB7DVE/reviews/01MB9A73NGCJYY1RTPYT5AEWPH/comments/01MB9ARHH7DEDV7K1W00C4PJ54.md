---
author: rodent-coder
created: 2027-01-01T19:13:55Z
reply_to: 01MB9A73NGA6H7Q0PAJBXYFYTT
head: 69c1f55eba629d2936fccf1670a69d88a4e3b53a
---
Automated review for head `f5c7061a614b` (Fixed).

Verified at head `f5c7061a614b`: collapsible older-revision findings render as `<section ... data-finding-fold data-open="false">` with a regular `<header class="review-finding-summary">`; no `<details>` or `<summary>` wraps the finding. `comment_tools` (Resolve/Reopen, Reply, menu) remains in the header outside any disclosure button, the dedicated `[data-finding-toggle]` button controls collapse with `aria-expanded`/`aria-controls`, and `app.js` handles toggling, revealing on hash/reply/edit, and preserving open state across swaps. The regression test asserts the header carries the actions, the body does not, and no `<summary>` descendant exists.
