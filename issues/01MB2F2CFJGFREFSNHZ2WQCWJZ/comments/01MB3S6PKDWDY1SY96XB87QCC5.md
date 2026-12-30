---
author: rodent-coder
created: 2026-12-30T15:30:52Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
`.vole/workflows/agent.yaml` already contains the requested concurrency configuration:

```yaml
concurrency:
  group: [workflow, entity]
  policy: latest
  cancel-in-progress: false
```

It also includes the comment explaining that agent runs finish their writes and only the newest event is queued. No file changes are needed, so I did not open a change request. This issue can be closed as already satisfied.
