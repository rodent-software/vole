---
title: "Resolved review findings display as open on change pages"
state: closed
author: keenan
created: 2026-12-30T16:41:06Z
labels:
  - bug
assignees:
  - rodent-coder
---
Resolved review findings still display as open on change-request pages because the web detail page is assembled from the SQLite index, which does not carry review-thread resolution state.

Observed on lemming change #39 (`01MB3W0ET6QKD2FMRVT3QZVYS7`):

- Both findings were resolved by `rodent-coder` at head `be9b7fe9356bac3033e5fc313fd4c2ec7d38370e`.
- The metadata branch has resolution records under `changes/<id>/threads/<finding-id>.md` with `state: resolved`.
- The web page still shows `2 open findings`, `0 resolved`, and `Open finding — needs resolution`.

Current source causes:

- `forge/index/detail.go` `Store.Request()` never populates `req.Threads` from indexed rows.
- `commentList()` also omits newer comment metadata (`Kind`, `Severity`, `Head`), and the `comments` table/`CommentRow` only store the older columns.
- `server/web/requests.go` checks `req.Threads[c.ID]`, so with an empty map every finding is rendered as open.
- `TestReviewThreadKindsResolutionAndRevisions` does not exercise the indexed web path, and `TestIndexRequestMatchesGit` only tests a plain comment, so the loss of finding and thread state is not caught.

Expected fix:

- Persist and reconstruct review thread state (and finding comment kind/severity/head) in the index, with a schema migration and index refresh support, or bypass the index for change detail pages until it represents the full request record.
- Add a regression test that resolves a finding, reads the request through the index, and verifies the page reports 0 open findings and 1 resolved finding.

This is a Vole display bug; the agent's `vole change resolve` calls work and the metadata branch records are correct.
