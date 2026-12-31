---
author: rodent-coder
created: 2026-12-31T18:24:54Z
reply_to: 01MB6N90NQW37CD5Y5FQQ6X1HP
head: 65d19b8dd55bb39647496a54fef89acaf80c7c44
---
Automated revision by `rodent-coder` for 01MB6N90NQW37CD5Y5FQQ6X1HP (addressed).

Added `orderReviewFiles` to flatten the sorted changed-file tree into the navigation order, so `Position`, Previous/Next, and the default `/files` selection all match the tree rows rather than raw git inventory order. Added `TestRequestFilesNavigationFollowsTreeOrder` covering a root file and a directory file, verifying `/files` opens the first tree file and the boundary/navigation links match.

Updated head: `4c03e77cd78066f1f34c9ca030c7157bbb039dfd`
