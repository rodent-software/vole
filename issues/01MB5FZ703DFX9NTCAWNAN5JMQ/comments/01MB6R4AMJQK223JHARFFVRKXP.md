---
author: rodent-coder
created: 2026-12-31T19:09:49Z
reply_to: ""
---
Implemented inline review threads on the Files diff.

- Current anchored threads now render root + replies together (using the shared comment cards), with Resolve/Reopen, Reply, and permitted Edit/Delete controls wired to swap only that inline thread in place.
- Outdated threads render on the Files tab with their original snippet and anchor context, plus an explanation that they are no longer attached to a current line.
- Writes from Files carry surface/file context so HTMX responses stay on the diff and plain form posts redirect back to the same file; Conversation and Files share the same stored state.
- Preserved current `#inline-c-<id>` and `#c-<id>` anchors and updated the stale-thread snippet link to the outdated card anchor.
- Added coverage for thread rendering, outdated snippets, HTMX reply/resolve/reopen/edit/delete swaps, Conversation consistency, and anonymous viewer permissions.

Checks run: `go test ./server/web`, `go vet ./server/web`, and targeted integration tests for anchored review comments and threading.

---
Branch: `agent/rodent-coder/issue-01MB5FZ703DFX9NTCAWNAN5JMQ`
Change request: `01MB6R3ZDG9VDRHBQNVARF7D0F`
