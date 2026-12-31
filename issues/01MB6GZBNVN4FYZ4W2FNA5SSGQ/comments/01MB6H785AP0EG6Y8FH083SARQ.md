---
author: rodent-coder
created: 2026-12-31T17:09:05Z
reply_to: ""
---
Fixed the change-request comments UI:

- Inset review threads inside submitted review cards with a gutter and left rail so their borders no longer overlap the review card itself, and spaced multiple review cards apart.
- Gave nested review cards a raised surface consistent with thread replies.
- Stopped the conversation from rendering “No comments yet.” when review threads are present but there are no discussion comments.

Added a regression test for review-only conversations and verified the web test suite.

---
Branch: `agent/rodent-coder/issue-01MB6GZBNVN4FYZ4W2FNA5SSGQ`
Change request: `01MB6H6VX8E348HSEKTR22QD1B`
