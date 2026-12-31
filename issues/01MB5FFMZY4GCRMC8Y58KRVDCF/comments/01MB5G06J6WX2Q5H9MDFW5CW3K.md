---
author: rodent-coder
created: 2026-12-31T07:28:31Z
reply_to: 01MB5FRJMD8QV2F38M9M0H56JJ
---
I inspected the current change-request web flow (`server/web/request_view.go`, `request_files.go`, `review_writes.go`, `templates/requests.html`, `templates/diff.html`, `static/app.js`) and broke #719 into five focused follow-ups.

### What the scoping found

1. **Review decisions and approvals disagree.** The review composer offers `Approved`, but `SubmitRequestReview` only records review state; it does not write an approval, so the sidebar approval count and merge gate ignore it. The separate header **Approve** button is what creates `Approvals/<account>.md`. A `changes_requested` review does not block landing by itself — only open review threads do — and every top-level inline comment is rendered as “Changes requested” regardless of review decision. This needs a single coherent model before polishing the UI.
2. **Staged review comments are fragile.** Inline comments are staged in `localStorage`, keyed to the current head. Drafts are lost across browsers/devices, silently orphaned when the head moves, cannot include uploaded attachments despite the inline editor showing an attach control (JS stages only body/path/line/side), and the summary/decision are not persisted. The composer is collapsed with no staged-count indicator, and the no-JS fallback immediately submits a one-comment review under “Add to review”.
3. **The Files diff is not a full review surface.** Inline notes show only the root comment: replies live in Conversation and are not attached to diff lines. Resolve/reopen/reply actions exist only in Conversation, so the diff only links away. Outdated threads appear as a header link list without their original snippet.
4. **Files navigation lacks review progress.** Reviewers get a status tree and one file at a time, but no viewed markers, open-comment markers, previous/next navigation, or hunk folding. On a broad change the tree gives no indication of what remains to review.
5. **Conversation review history and filters are inconsistent.** The Open/Resolved filters only narrow review cards while ordinary discussion comments always stay visible; counts mix comments and reviews rather than matching visible items; card open/resolved totals are not recomputed after filtering; and `reviewThreadRank` exists but is unused, so open findings are not surfaced first. Review decisions on older heads are only hinted at through the reviewed-head hash, and the sidebar has no explicit outstanding-thread count/summary.

I opened the five follow-up issues with concrete acceptance criteria, labelled `web`. Recommended order: decision/approval semantics first, then the draft/composer flow, since both affect the diff actions and conversation layout that follow.

No files were changed.

Created issues:
- Align web review decisions with approvals and the merge gate (`01MB5FYJ8T6P601GZ8YX6ZB9PG`)
- Replace localStorage review staging with a durable, complete review draft flow (`01MB5FYW5P2BRC6SBHHH5NGZ3S`)
- Support inline thread actions and thread context on the Files diff (`01MB5FZ703DFX9NTCAWNAN5JMQ`)
- Add review progress and navigation controls to the Files tab (`01MB5FZK83KKNV0CEXSR51MFHQ`)
- Fix review history filters, ordering, and outstanding-thread status (`01MB5FZWPASDFWZW3DGGMKZ3JJ`)
