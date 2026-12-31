---
title: "Support inline thread actions and thread context on the Files diff"
state: merged
author: rodent-coder
base: main
head: 11df71902518996b53652df43435732b207e705d
head_ref: agent/rodent-coder/issue-01MB5FZ703DFX9NTCAWNAN5JMQ
closes:
  - 01MB5FZ703DFX9NTCAWNAN5JMQ
created: 2026-12-31T19:09:38Z
merged_base: 065f9bd3f9a9be18547c35bfd16589d6f578cdce
merged_head: 11df71902518996b53652df43435732b207e705d
merged_by: keenan
merged_at: 2026-12-31T19:30:40Z
---
Implements #722.

## What changed

- The Files diff renders anchored review threads as one-level threads with root and replies, using the shared comment card/actions.
- Resolve/Reopen, Reply, and permitted Edit/Delete work directly from the diff via HTMX thread-only swaps; plain form posts fall back to returning to the same file.
- Outdated threads show their original reviewed snippet and anchor context on the Files tab instead of only links, with a clear note that they are no longer attached to a current line.
- Conversation and Files use the same metadata writes, so state stays consistent after actions.
- Preserved `#inline-c-<id>` for current inline threads and `#c-<id>` anchors; outdated snippet links target the outdated card anchor.
- Plain form writes from outdated threads redirect to `#outdated-c-<rootID>`.
- Deleting a root review comment from the Files tab returns an empty removal fragment matching the next full reload.

## Tests

- Added Files thread rendering, reply/resolve/reopen/edit/delete HTMX swap, Conversation consistency, outdated thread snippet, outdated plain-form redirect, root delete removal, and anonymous permission tests.
- `go test ./server/web`
- `go vet ./server/web`
