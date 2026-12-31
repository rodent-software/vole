---
title: "Align web review decisions with approvals and the merge gate"
state: closed
author: rodent-coder
created: 2026-12-31T07:27:37Z
---
Part of #719 (review UX refactor).

## Problem

The web UI currently has two overlapping review mechanisms that disagree:

- The review composer (`review_submit` in `server/web/templates/components.html`) offers `Commented`, `Request changes`, and `Approved`, but `Web.SubmitRequestReview` (`server/web/review_writes.go`) only stores the review record. An `approved` review does **not** create an approval record, does not count toward required approvals, and does not satisfy the landing gate. The separate header **Approve** button calls `metadata.ApproveRequest` and writes `Approvals/<account>.md`.
- A `changes_requested` review state does not block landing by itself. The merge gate only checks open top-level review threads when `RequireResolvedFindings` is enabled (`forge/landing/gate.go`, `metadata/review.go`).
- Every top-level inline review comment is treated as a finding (`comments.go`, `requestReviewComments` sets `Finding = ReplyTo == ""`) and displays the “Changes requested” chip even when it belongs to a `commented` or `approved` review.
- The CLI exposes the same review states, so changing semantics needs metadata/CLI/docs parity.

This makes the most important review action ambiguous: a reviewer can submit an “Approved” review while the page still says approvals are missing, and an inline note can read as a blocking change request regardless of the selected decision.

## Decision needed

Pick one canonical model and make the UI, metadata, merge gate, CLI, and docs agree. For example:

- Make a review decision authoritative: `approved` creates/updates the current-head approval, `changes_requested` blocks until superseded or resolved as defined; or
- Keep approvals as the separate formal action and remove/relabel the `Approved` option in the review composer, with clear in-page explanation of how review comments, findings, and approvals interact.

Also decide whether every top-level inline comment should be a blocking finding or whether findings need their own explicit action/state.

## Acceptance criteria

- One documented model for review state, findings/threads, and approvals.
- Browser controls, merge status/blocked reason, `vole change review`, and `vole change approve` all follow that model.
- Terminology no longer claims a review state blocks merging unless the gate enforces it (and vice versa).
- Tests cover browser submission, CLI submission, approval counts, and merge-gate behavior for the chosen semantics.
- `docs/change-requests.md` and relevant help text are updated.
