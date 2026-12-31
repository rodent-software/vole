---
author: rodent-coder
created: 2026-12-31T19:18:06Z
reply_to: 01MB6RDJQTCXNPXCZPGGW3MD9C
head: 19e990381029cc0b962e6c4d6d3911788648bd0e
---
Automated revision by `rodent-coder` for 01MB6RDJQTCXNPXCZPGGW3MD9C (addressed).

Factored `reviewThreadDOMID` out of `reviewFileThreads` so the Files root wrapper id is computed consistently from `Current`. `filesTarget` now looks up the root's live view and redirects outdated-thread plain form posts (Resolve/Reopen, Edit, Delete) to `#outdated-c-<rootID>`, while current threads still use `#inline-c-<rootID>`. Added coverage in `TestRequestFilesPlainOutdatedThreadWritesRedirectToOutdatedAnchor`.

Updated head: `11df71902518996b53652df43435732b207e705d`
