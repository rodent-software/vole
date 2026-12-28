---
title: "ci: supersede older runs per branch and workflow"
state: merged
author: keenan
base: main
head: 8fdcf3933ac86cf499f9ee1fe820037f5f069c8f
head_ref: ci/workflow-concurrency
created: 2026-12-27T23:49:32Z
merged_base: d58ad74832622cd772dd7725555976c921c59a31
merged_head: 8fdcf3933ac86cf499f9ee1fe820037f5f069c8f
merged_by: keenan
merged_at: 2026-12-28T00:02:24Z
---
Add workflow-level concurrency to the branch CI and docs workflows.

`verify` and `docs` now use:

```yaml
concurrency:
  group: [workflow, branch]
  policy: latest
  cancel-in-progress: true
```

This supersedes older queued or running runs of the same workflow and branch
when a newer push arrives, including repeated pushes for the same commit and
force-pushes. It prevents back-to-back updates from occupying a single runner
slot twice while leaving distinct workflows independent. Tag-triggered release
workflows are unchanged and are not canceled by branch activity.

The updated server binary is required to parse the new workflow block; it was
deployed before this branch was pushed.
