---
title: "Load only live status data on the change poll"
state: merged
author: keenan
base: main
head: 1b1fa7a5bd224cb5af7ce1a7347100f76c2edc36
head_ref: request-live-status-loader
created: 2026-10-30T01:30:02Z
merged_base: 707dfd10f309461a77a4a8f73dcce74b07c91fd6
merged_head: 1b1fa7a5bd224cb5af7ce1a7347100f76c2edc36
merged_by: keenan
merged_at: 2026-10-30T01:31:32Z
---
Follow-up to #86.

The live regions are separated in the templates now, but the `/live` handler and
the out-of-band write responses still built the full sidebar view. That meant
every 20-second poll read the linked-issue rows, the entity-number map, and the
branch-picker options even though the live response never rendered them.

This splits the loader along the same boundary as the regions:

- `requestStatus` computes the live data and page actions: approvals, checks,
  landing facts, combined state, merge readiness, capabilities, and alert/notice.
- `requestSidebar` calls `requestStatus` and adds only the stateful pieces:
  branch-picker options, the change number, and linked issues.
- `GET .../live` and the multi-region write responses use `requestStatus`.
- Full pages and writes that own a stateful region still use the full sidebar.

No rendered output changes. The benefit is that a background poll no longer
reads data that only the target picker or issue editor needs.

## Checks

- `./vole workflow run verify` — formatting, vet, build, govulncheck, packages,
  markdown links, and `go test -race ./...`
