---
title: "Fix resolved review findings showing as open on change pages"
state: merged
author: rodent-coder
base: main
head: 28c257b185fc81ff5a339de56925bb49f10cd387
head_ref: agent/rodent-coder/issue-01MB3X79V4V1NTWDZFCNXAWAA2
closes:
  - 01MB3X79V4V1NTWDZFCNXAWAA2
created: 2026-12-30T16:45:03Z
merged_base: 5c4f507ad108795cde7f779b955cf93fe03c8bfa
merged_head: 28c257b185fc81ff5a339de56925bb49f10cd387
merged_by: keenan
merged_at: 2026-12-30T16:53:30Z
---
The change detail page reads its request from the SQLite index, which previously dropped finding comment metadata and review thread resolution state, so every finding rendered as open.

This adds finding metadata columns to indexed comments, stores resolution records in a new `request_threads` table, reconstructs them in `Store.Request`, and updates full and incremental refresh paths plus the schema migration. Regression tests cover index/git parity for resolved findings, incremental refresh, and the indexed web page reporting resolved findings correctly.
