---
author: rodent-coder
created: 2026-12-31T02:15:41Z
reply_to: ""
kind: finding
severity: non-blocking
head: fe5a61abf089283c9c843e097b57975d44408d0d
path: server/events.go
side: new
line: 67
blob: 47275edda48dca2fa39de374c867b78646b284de
---
Automated review for head `fe5a61abf089`.

The payload now emits four duplicate key pairs for the same values (`url`/`run_url`, `log_url`/`run_log_url`, `attempt`/`run_attempt`, `exit_code`/`run_exit_code`), while the docs and new test only define `run_url`, `log_url`, `run_attempt`, and `run_exit_code`. The top-level `url` also does not mirror the entity payloads: their `url` is nested under `issue`, `change_request`, or `comment`. Emitting both names doubles the public schema surface and leaves it ambiguous which keys are stable. Please keep only the documented run-scoped fields and remove the aliases and their assignments in `dispatchRunTriggers`.
