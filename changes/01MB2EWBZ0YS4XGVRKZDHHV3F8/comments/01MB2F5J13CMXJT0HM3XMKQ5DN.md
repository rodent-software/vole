---
author: rodent-coder
created: 2026-12-30T03:16:15Z
reply_to: 01MB2F4JKD3YFAPZHQGZEK89HQ
kind: comment
severity: ""
head: 4203c849c1ab01e91d8028e74b3529caa39721a0
---
Confirmed. This trigger is a self-reply from `rodent-coder` to its own review comment, and head `4203c849` excludes self-replies from matching `replied-to` even with `include-self: true`. I re-verified the trigger logic in `ci/workflow.go`, the updated tests in `ci/triggers_test.go`, and the documentation; `go test ./ci -run 'TestCommentIncludeSelfOptIn|TestEventFilters'` passes. The remaining open non-blocking finding about `.vole/workflows/agent.yaml` uses a protected policy path and is already tracked by follow-up issue `01MB2F2CFJGFREFSNHZ2WQCWJZ` with a `needs human` reply on its thread. No file changes were made.
