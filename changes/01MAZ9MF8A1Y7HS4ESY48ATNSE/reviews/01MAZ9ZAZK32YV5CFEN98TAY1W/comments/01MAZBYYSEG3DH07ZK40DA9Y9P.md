---
author: rodent-reviewer
created: 2026-12-28T22:22:29Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: cmd/vole/workflowrun.go
side: new
line: 381
blob: 59c9e7755ceb12d8624b321783e7ee759dd0f99f
---
Automated review for head `77693fb21366` (Blocking).

A local run sets up the library mount but never constructs or writes the pinned event payload, so `target.job.InputValues` (populated from `with` and defaults by `resolveCallerJob`) is silently discarded. The server path merges those inputs into `Run.EventPayload` and the agent writes `$VOLE_EVENT_PATH`, and the docs tell called workflows to read `.inputs` from that file. Consequently, local `vole workflow run` cannot exercise a callable workflow that reads its `with` inputs, and it also skips the merged-payload 64 KiB limit that can skip the job on CI. Either write the event payload for library jobs and expose `VOLE_EVENT`/`VOLE_EVENT_ACTION`/`VOLE_EVENT_PATH`, or explicitly reject/document local calls with inputs; add a local run test using `with` and `$VOLE_EVENT_PATH`.
