---
title: "Add review thread kinds, resolution, and revision state"
state: merged
author: keenan
base: main
head: 5611686361b4c35e1dac0016255a75490c9fa746
head_ref: feat/review-thread-ux
created: 2026-12-29T17:15:41Z
merged_base: b0e2a79102710f1b2d7a3d59d70d02b7753912ea
merged_head: 5611686361b4c35e1dac0016255a75490c9fa746
merged_by: keenan
merged_at: 2026-12-29T17:29:24Z
---
Improve review-thread UX and give the automated reviewer/coder a shared conversation model.

- Add `kind: comment | finding`, finding `severity`, and comment `head` metadata. Legacy anchored comments remain findings and unanchored comments remain discussion.
- Add per-finding resolution records (`changes/<id>/threads/<root>.md`) with resolve/reopen CLI commands (`vole change resolve` / `unresolve`) and a contributor-allowed push rule that enforces the recorded resolver.
- Add `vole change threads <id> --format json` with anchors, current/stale state, head, older-revision flag, replies, and resolution state for agents.
- Web UI: finding/comment badges, open/resolved counts, filters (all/open/resolved/outdated), current-head vs earlier-revision sections, resolve/reopen controls, outdated-anchor notices, and Files-tab outdated-thread links instead of silently hiding stale comments. Plain comments never show resolve controls or count as review debt.
- Update change-request docs and regenerate CLI reference.

Tests cover metadata parsing/validation/writes, CLI lifecycle/JSON, web kinds/filters/resolution/revisions, hook permissions/spoof refusal, plus existing suites, lint, strict docs build, and coverage floor.
