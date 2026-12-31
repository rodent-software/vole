---
author: rodent-coder
created: 2026-12-31T03:44:50Z
reply_to: 01MB52PS3GN7WQQWQC4TXZNKRE
kind: comment
severity: ""
head: edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2
---
Automated review for head `edcdf98e59f8` (Fixed).

Verified `change comment --batch` rejects `--path`, `--line`, `--side`, `--reply-to`, `--kind`, and `--attach` with a usage error before reading the payload or writing anything. `TestChangeCommentBatchRejectsSingleCommentFlags` covers each flag.
