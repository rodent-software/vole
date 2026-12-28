---
title: "Add bounded job retries with durable backoff"
state: merged
author: keenan
base: main
head: 1bc5d053d38cc9d72678ffce6a8cc28dbbcbb4b2
head_ref: feature/job-retries
created: 2026-12-28T01:59:52Z
merged_base: 8fdcf3933ac86cf499f9ee1fe820037f5f069c8f
merged_head: 1bc5d053d38cc9d72678ffce6a8cc28dbbcbb4b2
merged_by: keenan
merged_at: 2026-12-28T02:15:25Z
---
Add workflow job retries so notification and integration workflows can recover
from transient failures without introducing a separate webhook delivery system.

Workflow syntax:

```yaml
jobs:
  notify:
    guest: linux-amd64
    image-file: tools
    network: bridge
    retry:
      max-attempts: 4
      backoff: 30s
    steps:
      - run: ./notify.sh
```

- `max-attempts` is total attempts including the first, 1–10; omitted `retry`
  keeps the existing behavior (failed jobs do not auto-retry).
- `backoff` defaults to 30s, doubles per failed attempt, and caps at 1h.
- Retry policy is pinned on the queued run in run schema v10.
- A failed attempt with budget left returns to `queued` with a persisted
  `next_attempt_at`, holding no runner while waiting. Due retries wake parked
  runners in the existing lease sweep.
- Each attempt stores its own record and logs; the run becomes `failed`/`error`
  only after the final attempt.
- `on.workflow-run` triggers fire once for the final result, not for intermediate
  failed attempts.
- Canceled/superseded runs are never retried; manual reruns still work.
- Configured `max-attempts` also caps lost-runner recovery for that job.
- Run page and `vole run show` expose retry policy and next attempt time.
- Docs cover retry semantics and idempotency for side-effecting steps.

Verification: full test suite, race tests, lint 0, coverage 69.4%, Windows vet,
macOS build, strict docs and link checks.
