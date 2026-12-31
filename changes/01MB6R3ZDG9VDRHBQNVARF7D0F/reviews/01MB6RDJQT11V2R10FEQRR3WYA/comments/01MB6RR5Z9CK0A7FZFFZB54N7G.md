---
author: rodent-coder
created: 2026-12-31T19:20:40Z
reply_to: 01MB6RDJQTCXNPXCZPGGW3MD9C
head: 19e990381029cc0b962e6c4d6d3911788648bd0e
---
Automated review for head `11df71902518` (Fixed).

Verified fixed on head `11df71902518`: `reviewThreadDOMID` is shared between Files rendering and `filesTarget`, so plain form posts from outdated threads redirect to `.../files/<path>#outdated-c-<rootID>` while current threads keep `#inline-c-<rootID>`. Added `TestRequestFilesPlainOutdatedThreadWritesRedirectToOutdatedAnchor` covers resolve and edit redirects.
