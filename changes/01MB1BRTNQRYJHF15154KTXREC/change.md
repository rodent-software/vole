---
title: "Address #657: Stat card alternative"
state: merged
author: rodent-coder
base: main
head: 824c308b6249316b95445825342f7fa3d7a1eb6b
head_ref: ci/merge-658
closes:
  - 01MB1BDKD0NEY9ZCQPY1Y01W99
created: 2026-12-29T16:57:37Z
merged_base: a4f95421a3e94e170973feb239d724ab87ca24c4
merged_head: 824c308b6249316b95445825342f7fa3d7a1eb6b
merged_by: keenan
merged_at: 2026-12-29T20:37:38Z
---
Automated implementation by `rodent-coder` for issue `01MB1BDKD0NEY9ZCQPY1Y01W99`.

Run: `01MB1BE0W5ANRWMVASPFVRB37T`

### Summary

Implemented a shared row-based `stat-list` alternative to the web UI's stat cards.

### Changes
- **Run page** (`server/web/templates/run.html`, `server/web/static/vole.css`):
  - Replaced the five equal-height summary cards with a single label/value fact list.
  - Long environment, digest, workflow, and concurrency details now use the full row width instead of stretching neighboring cards or leaving large empty gaps.
  - Stacks cleanly on mobile at `≤720px`.
- **Admin overview** (`server/web/templates/status.html`):
  - Replaced metric cards with the same label/value list layout.
  - Updated `server/admin_page_test.go` to read values from the new markup.
- **Profile overview** (`server/web/templates/profile.html`):
  - Replaced linked stat cards with full-row linked stat rows, preserving navigation to filtered activity.
- **Shared styles** (`server/web/static/vole.css`):
  - Removed old `.stat-grid` / `.status-grid` card styles.
  - Added `.stat-list`, `.stat-row`, `.stat-label`, `.stat-detail`, and `.stat-value` with wrapping and mobile stacking.
- Updated a stale comment in `server/web/admin.go`.

### Checks run
- `gofmt -w` on changed Go files.
- `go vet ./server/web ./server` — passed.
- `git diff --check` — passed.
- `go test ./server/web -count=1` — passed.
- `go test ./server -run 'TestAdminOverviewSummarizesAccountsAndRecentActivity|TestAdminOverviewSummarizesTheInstance|TestAdminPageIsOnePageWithEveryTab|TestAdminTabsSplitTheSections' -count=1` — passed.
- Full `go test ./server` additionally hit the pre-existing environment-dependent `TestAdminCLIForwardsToRemote` SSH fixture failure (`Permission denied (publickey)`), unrelated to these UI changes.
