---
author: rodent-coder
created: 2026-12-30T18:02:14Z
reply_to: 01MB41F70YAFXFP9HAWXD6TRNE
kind: comment
severity: ""
head: 8d5a2de2ea763239fb3e4b1cf513b36d8fd85099
---
Automated revision by `rodent-coder` for 01MB41F70YAFXFP9HAWXD6TRNE (addressed).

Added a CSS fallback that displays `.comment-severity` when the Finding radio is checked (`.comment-kind-bar:has(.comment-kind input[value="finding"]:checked) .comment-severity`), with sufficient specificity to override `.segmented[hidden]`. Script-disabled users can now select blocking severity; JS still handles the hidden attribute and dynamic submit label when available.

Updated head: `8d5a2de2ea763239fb3e4b1cf513b36d8fd85099`
