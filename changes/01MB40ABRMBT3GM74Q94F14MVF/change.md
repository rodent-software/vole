---
title: "Improve workflow run table"
state: open
author: rodent-coder
base: main
head: e32c24e97111f2978cf1098ba2fa65ee671082bd
head_ref: agent/rodent-coder/issue-01MB3ZYDQHECRACPQBV8HQWH15
closes:
  - 01MB3ZYDQHECRACPQBV8HQWH15
created: 2026-12-30T17:35:12Z
---
Rework the run page summary so timing metrics, source details, and execution provenance are grouped instead of stacked as one flat metrics table.

## What changed

- **Top metrics band**: Duration, Queue wait, and Platform are arranged side by side, keeping the short at-a-glance values together.
- **Source section**: Commit and Workflow keep their labelled details in two columns on wide screens.
- **Execution section**: Image, Digest, Job definition, Blob, Files, and Secrets each get their own labelled row with plain monospace values instead of colored chip clutter in one long paragraph. The section is only rendered when provenance data exists.
- **Queue wait wording**: a run that finished without starting now reads "while queued" (or "before it stopped") rather than "so far".
- **Responsive layout**: the metrics band stacks, the source columns collapse, and detail labels move above values on narrow screens.

## Verification

- Added `TestRunSummarySeparatesMetricsFromProvenance` covering the grouped layout, provenance rows, and finished queue-wait wording.
- `go vet ./server/web`
- `go test ./server/web`

## Screenshots

- Desktop (canceled run with pinned image/job provenance): attached `run-summary-desktop.png`
- Mobile (successful run): attached `run-summary-mobile.png`

Closes #695
