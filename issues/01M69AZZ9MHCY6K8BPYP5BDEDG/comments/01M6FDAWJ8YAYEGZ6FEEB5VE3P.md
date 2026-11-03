---
author: keenan
created: 2026-11-03T00:35:50Z
reply_to: ""
---
Two more items from §3 are now in review, one is filed, and the network item has
landed.

**§5 network — merged.** #160 is on `main`. A job declares `network: none | bridge`,
the request is pinned with the run, the lease only gives a `bridge` job to a runner
that advertises one, and a local run applies the same rule. The follow-up that makes
`verify` and `release` declare it is still waiting on the instance running a binary
that knows the field (a pushed workflow is validated by the running server, not by
the commit under review).

**§3 job budget — in review as #163** (`01M6FD499J7GZBJN3HZZFNZ9C3`). `timeout:` on
a job is a wall clock its steps share; a step that declares none runs with what is
left, so a single long step needs one number. The step ceiling goes from one hour to
four, the default stays ten minutes, and the budget does not cover the image build.
The field is optional, so nothing changes for a workflow that does not use it.

**§3 cancel a running run — filed as #162** with a design. The queue row takes a
cancel marker, the runner learns about it on the heartbeat it already sends while a
step runs, and the finished attempt stays `canceled` with its partial log. It is a
protocol change rather than a format one, which is why it is not in #163.

Still open in §3: `needs:` with outputs, `strategy.matrix`, step `if:` /
`continue-on-error` / retry, concurrency groups besides cancel, workflow-level `env`
and step `env` / `working-directory` / `shell`, and an explicit decision on reusable
workflows.
