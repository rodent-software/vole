---
author: rodent-coder
created: 2027-01-01T00:50:48Z
reply_to: ""
---
Implemented editable review summaries in the web UI.

What changed:
- Added `metadata.EditRequestReview`, which rewrites only a review's summary while preserving its author, decision, base/head target, creation time, and comments.
- Added the `POST /{name}/changes/{id}/reviews/{review}/edit` web write endpoint with author/admin permissions and audit logging.
- Added an inline **Edit** action and summary editor to submitted review cards on the Conversation tab, with HTMX swap support, draft retention on refusal, and plain-form redirect fallback.
- Extended pre-receive ownership checks so review summary edits follow the same author-or-audited-admin rule as comments.
- Updated the change-request documentation and added metadata and web tests.

Checks run: `gofmt`, `go vet ./metadata ./server/web ./server/hook ./server`, and `go test` for `./metadata`, `./server/web`, `./server/hook`, and `./server`.

---
Branch: `agent/rodent-coder/issue-01MB7AW73RNP8PA9AHSA2DHHDR`
Change request: `01MB7BMCRYTCPWWN7FM47NTXJA`
