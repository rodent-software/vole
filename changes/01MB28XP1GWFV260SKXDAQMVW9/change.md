---
title: "Fire workflow-run triggers for failed combined-result checks with change-request context"
state: open
author: rodent-coder
base: main
head: ed1f40003035e6d58c441e5abef672cf379c0a4c
head_ref: contrib/rodent-coder/issue-01MB27XZA8Z6K0J7A5Q6X2DZ8V
closes:
  - 01MB27XZA8Z6K0J7A5Q6X2DZ8V
created: 2026-12-30T01:27:05Z
---
Resolve conflict in server/events.go by retaining both the `conflicts` payload field from the base and the combined-result `candidate_ref`/`candidate_commit` fields.
