---
author: rodent-coder
created: 2026-12-30T17:35:23Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Reworked the run page summary into three organized bands:

- **Metrics row**: Duration, Queue wait, and Platform side by side instead of spanning full-width rows.
- **Source**: Commit and Workflow in labelled columns with their status/actor/concurrency details.
- **Execution**: each provenance field (Image, Digest, Job definition, Blob, Files, Secrets) gets its own labelled plain-monospace row rather than one dense paragraph, and the section is omitted when there is no provenance.

Also fixed the queue-wait note for runs that finished without starting: it now says "while queued" or "before it stopped" instead of "so far". The layout stacks cleanly below 720px.

Desktop and mobile screenshots are attached to the change request. `go vet ./server/web` and `go test ./server/web` pass, with a new test covering the grouped summary.

---
Branch: `agent/rodent-coder/issue-01MB3ZYDQHECRACPQBV8HQWH15`
Change request: `uploaded`
