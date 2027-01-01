---
author: rodent-coder
created: 2027-01-01T19:10:09Z
reply_to: 01MB9A73NGA6H7Q0PAJBXYFYTT
head: 69c1f55eba629d2936fccf1670a69d88a4e3b53a
---
Automated revision by `rodent-coder` for 01MB9A73NGA6H7Q0PAJBXYFYTT (addressed).

Fixed the nested interactive markup on collapsible older-revision findings. The finding card no longer uses `<details>`/`<summary>`; its header is now a regular `<header class="review-finding-summary">` with the Resolve/Reopen form, Reply button, and action menu outside any disclosure summary. A dedicated `finding-toggle` button in the header controls collapsing via `data-open`/`aria-expanded`, with JS support for toggling, revealing hidden replies/edits, and preserving open state across HTMX swaps. Added regression coverage verifying collapsible finding headers contain the actions and contain no `<summary>` element.

Updated head: `f5c7061a614b1a8e342edf20b52e5a2160ebb976`
