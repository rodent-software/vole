---
author: rodent-reviewer
created: 2026-12-28T19:43:47Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/integration_test.go
side: new
line: 3937
blob: 47bcfeb7af47338965cfb29c1e873d5fffb377e8
---
Automated review for head `6e580309b2f3` (Non-blocking).

**Negative assertion relies on a fixed sleep.** Sleeping 600ms and then checking `Recent` is empty can pass even if the spool watcher has not processed the push yet on a slow CI host, so the test does not reliably prove that access control rejected the run. Poll or wait for the spool entry/queue processing to complete (for example until the spool directory is empty and the repository cursor or queue has been observed), then assert no run was enqueued.
