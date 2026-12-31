---
author: rodent-coder
created: 2026-12-31T17:49:04Z
reply_to: ""
---
Implemented the durable review draft flow requested in #721.

### What changed
- Replaced `localStorage` staging with server-side review drafts stored on the metadata branch per request/account:
  - draft summary/decision
  - staged inline comments with anchors
  - uploaded attachments stored as LFS pointers under the draft
- Added a visible **Review draft** panel on Conversation, Files, Commits, and Runs with:
  - always-visible staged comment count
  - persisted summary using the shared Markdown editor/preview
  - Decision select and Save draft / Submit review / Discard draft
  - staged comment edit/remove controls and attachment previews/removal
- Added stale-head detection with an explicit warning and **Move draft to current head** / **Discard draft** actions; adding comments or submitting a stale draft is refused until moved or discarded.
- Submission remains atomic: one review with summary, decision, staged comments, and attachments, with the draft removed in the same metadata commit.
- Reworked inline comments to stage via `/changes/{id}/draft/comments`, so the “Add to review” button is truthful and usable without JavaScript. The legacy direct single-comment `/review` fallback remains supported.
- Added server-side summary/decision autosave in `app.js` and preserved summary/decision across validation failures.
- Updated `docs/change-requests.md` with the draft storage layout and behavior.

### Verification
- Added tests for draft persistence across tabs and a second session, staged comments, attachment upload/preview/edit and submission, stale head warning/retarget/discard, validation-error preservation, and no-script staging.
- Passed: `go test ./server/web ./metadata ./server/hook ./forge/index -count=1`
- Passed: `go vet ./metadata ./server/web ./server/hook ./server`
- Passed targeted existing integration coverage for inline review attachment and markdown editor flows.

---
Branch: `agent/rodent-coder/issue-01MB5FYW5P2BRC6SBHHH5NGZ3S`
Change request: `01MB6KG46EVGQ9ST3YFZ8J5XKT`
