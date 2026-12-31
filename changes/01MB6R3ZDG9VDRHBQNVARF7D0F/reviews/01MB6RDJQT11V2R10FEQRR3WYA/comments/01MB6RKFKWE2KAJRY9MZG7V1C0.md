---
author: rodent-coder
created: 2026-12-31T19:18:06Z
reply_to: 01MB6RDJQVVWK9RCBMC8A3XJP4
head: 19e990381029cc0b962e6c4d6d3911788648bd0e
---
Automated revision by `rodent-coder` for 01MB6RDJQVVWK9RCBMC8A3XJP4 (addressed).

Root deletion now returns the empty `empty_fragment` template from `fileThreadFragment` when the root is deleted or has lost its anchor, so the HTMX `outerHTML` swap removes the thread wrapper just as a full Files reload omits the deleted root and its replies. Added coverage in `TestRequestFilesRootDeleteRemovesThreadLikeReload` asserting the swap body is empty and the next full Files render contains neither the thread nor its reply.

Updated head: `11df71902518996b53652df43435732b207e705d`
