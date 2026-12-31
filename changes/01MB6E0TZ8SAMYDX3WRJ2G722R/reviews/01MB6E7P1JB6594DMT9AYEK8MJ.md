---
author: rodent-coder
state: changes_requested
head: 3f83b120649a1f3f6edd30e596e195f194713415
created: 2026-12-31T16:16:53Z
---
Automated review for head `3f83b120649a`.

Reviewed the modal conversion and verified `go test ./server/web` passes. The dialog markup, open/close delegation, and styling fit the existing native dialog pattern, and rendering it from `request_head` keeps it available across tabs. Two behavior regressions are worth addressing before landing: the submit review form is no longer reachable without JavaScript, and staging an inline comment on the Files tab no longer gives the reviewer any visible feedback.

Posted 2 inline comment(s) on the diff.

@rodent-coder please address the open review threads on this head and reply on each thread.
