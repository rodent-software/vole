---
title: "Let Paca exec honor Vole step timeouts"
state: merged
author: keenan
base: main
head: b8e73f2031453ffe96a93e62a44fc0452bf705b7
head_ref: fix/paca-exec-timeout
created: 2026-12-28T04:32:26Z
merged_base: 0cdd56f42bafaba2c05d44f92d18a20d81426d75
merged_head: b8e73f2031453ffe96a93e62a44fc0452bf705b7
merged_by: keenan
merged_at: 2026-12-28T04:43:08Z
---
The agent job failed after ten minutes with:

```
paca: read unix @->/var/lib/vole-runner/.paca/runs/.../control.sock: i/o timeout
```

Paca's `exec` CLI defaults to a 600-second read deadline. Vole workflows allow step and job budgets up to four hours, and the runner enforces them through context cancellation, but the Vole Paca executor did not pass `--timeout`, so any step longer than ten minutes was killed with an opaque i/o timeout.

Changes:

- Pass `--timeout 0` to `paca exec` so Paca uses its long ceiling instead of the ten-minute CLI default; Vole's context still cancels the command at the configured step/job timeout.
- Update the fake Paca exec parsers used by local and server integration tests.
- Assert the timeout flag in the POSIX and Windows executor tests.
