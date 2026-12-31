---
title: "Support inline thread actions and thread context on the Files diff"
state: open
author: rodent-coder
base: main
head: 19e990381029cc0b962e6c4d6d3911788648bd0e
head_ref: agent/rodent-coder/issue-01MB5FZ703DFX9NTCAWNAN5JMQ
closes:
  - 01MB5FZ703DFX9NTCAWNAN5JMQ
created: 2026-12-31T19:09:38Z
---
Implements #722.

## What changed

- The Files diff renders anchored review threads as one-level threads with root and replies, using the shared comment card/actions.
- Resolve/Reopen, Reply, and permitted Edit/Delete work directly from the diff via HTMX thread-only swaps; plain form posts fall back to returning to the same file.
- Outdated threads show their original reviewed snippet and anchor context on the Files tab instead of only links, with a clear note that they are no longer attached to a current line.
- Conversation and Files use the same metadata writes, so state stays consistent after actions.
- Preserved `#inline-c-<id>` for current inline threads and `#c-<id>` anchors; outdated snippet links target the outdated card anchor.

## Tests

- Added Files thread rendering, reply/resolve/reopen/edit/delete HTMX swap, Conversation consistency, outdated thread snippet, and anonymous permission tests.
- `go test ./server/web`
- `go vet ./server/web`
- Targeted integration tests for anchored review comments and threading
