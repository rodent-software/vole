---
title: "Improve workflow run table"
state: merged
author: rodent-coder
base: main
head: 97ba698afa78f8b2a4e9db53acd047a080add390
head_ref: agent/rodent-coder/issue-01MB3ZYDQHECRACPQBV8HQWH15
closes:
  - 01MB3ZYDQHECRACPQBV8HQWH15
created: 2026-12-30T17:35:12Z
merged_base: e57bdb5db86d733c3bf5f7826f302fa8636d7fb3
merged_head: 97ba698afa78f8b2a4e9db53acd047a080add390
merged_by: keenan
merged_at: 2026-12-30T18:48:23Z
---
Rework the run page summary so timing metrics, source details, and execution provenance are grouped instead of stacked as one flat metrics table, with detailed provenance collapsed by default.

## What changed

- **Top metrics band**: Duration, Queue wait, and Platform are arranged side by side, keeping the short at-a-glance values together.
- **Collapsed provenance**: Source and Execution are closed `<details>` disclosures by default, so the summary only shows the metrics band until a section is expanded.
- **Source section**: Commit and Workflow keep their labelled details in two columns on wide screens.
- **Execution section**: Image, Digest, Job definition, Blob, Files, and Secrets each get their own labelled row with plain monospace values instead of colored chip clutter in one long paragraph. The section is only rendered when provenance data exists.
- **Queue wait wording**: a run that finished without starting now reads "while queued" (or "before it stopped") rather than "so far".
- **Responsive layout**: the metrics band stacks, the source columns collapse, and detail labels move above values on narrow screens.

## Verification

- Added `TestRunSummarySeparatesMetricsFromProvenance` covering the grouped layout, collapsed-by-default provenance disclosures, provenance rows, and finished queue-wait wording.
- `go vet ./server/web`
- `go test ./server/web`

## Screenshots

- The attached desktop and mobile screenshots show the earlier grouped layout before Source and Execution were collapsed by default.

Closes #695
