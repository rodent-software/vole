---
author: keenan
created: 2026-11-03T16:54:05Z
reply_to: ""
---
Rerun is in 7029186, so the gap I named above is closed.

- `vole run rerun <id> [--remote <name|url>]` queues a finished run again with the job
  it already pinned. A queued or running run is refused, because that would run the
  same job twice rather than queue it again.
- Both verbs share one target resolver, so a repository or run refused for cancel is
  refused for rerun with the same words, and both check the same `CanTriage`
  capability the page checks.
- Audit actions are `run.cancel` and `run.rerun` for both transports; the web's
  `web.run.rerun` was renamed for the same reason as cancel.
- Tests cover rerunning a finished run over SSH, refusing a running one, and the audit
  record. `vole workflow run verify` passes on 7029186.

The request now offers the same two run actions through either transport.
