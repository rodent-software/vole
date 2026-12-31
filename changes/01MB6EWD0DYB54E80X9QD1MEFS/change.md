---
title: "Make submitted reviews the canonical approval and changes-requested path"
state: merged
author: keenan
base: main
head: 75ac6cbdcb7adc6a52e1985704f555bd858236cb
head_ref: feat/review-approvals
closes:
  - 01MB5FYJ8T6P601GZ8YX6ZB9PG
created: 2026-12-31T16:28:12Z
merged_base: 29fc77e2e0f171ef2668f638b470edb42a326405
merged_head: 75ac6cbdcb7adc6a52e1985704f555bd858236cb
merged_by: keenan
merged_at: 2026-12-31T16:28:26Z
---
Approved review submissions now write the current approval record atomically, and changes_requested or dismissed reviews withdraw the reviewer's approval. The standalone change approve command, web approve/unapprove routes, and header controls are removed; the web review form carries base/head to refuse stale submissions and offers Withdraw approval. Reviews record their reviewed base, active changes_requested decisions block landing until superseded or dismissed, and review-thread chips now say Unresolved/Resolved rather than Changes requested. Docs, CLI reference, activity readiness, and tests cover the unified model.
