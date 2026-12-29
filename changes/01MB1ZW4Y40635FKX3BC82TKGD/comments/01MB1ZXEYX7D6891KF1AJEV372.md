---
author: rodent-reviewer
created: 2026-12-29T22:49:41Z
reply_to: ""
kind: finding
severity: non-blocking
head: ef716e6496a280e6247d9468bb5a605e9068938a
path: docs/workflows.md
side: new
line: 354
blob: 293fe4bfb4a93eb2297235d8b52d7a342573d95a
---
Automated review for head `ef716e6496a2` (Non-blocking).

This passage still says a caller job may contain only `name`, `uses`, `with`, and `secrets`, and the `uses` section at line 1443 repeats that "any other key is an error." Both now contradict the newly allowed `acts-as` and the updated job-fields table at line 1374. Please update both passages to include `acts-as` (for example, noting that the caller's value overrides a default in the shared definition).
