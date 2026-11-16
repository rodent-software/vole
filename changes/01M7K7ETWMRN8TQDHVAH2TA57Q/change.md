---
title: "Make run pages step-aware and easier to scan"
state: merged
author: keenan
base: main
head: e653853a52ede660a589caeddd1bf46d5101f853
head_ref: run-page-improvements
created: 2026-11-16T22:25:48Z
merged_base: fdd0b3e8373da4c684c73d88f997c3917966ac50
merged_head: e653853a52ede660a589caeddd1bf46d5101f853
merged_by: keenan
merged_at: 2026-11-16T22:31:16Z
---
## Summary

Improve the run detail and runs list surfaces so a running job is readable while it is happening, and so finished logs are one coherent view rather than a stack of collapsible step logs.

- Stream structured step start/finish events from the runner over the existing runner channel. The server validates them against the lease and pinned workflow, stores in-flight steps in `run_live_steps`, and clears them when the attempt finishes.
- Show live step tabs on the run page. The running step is selected automatically and its byte range is tailed; completed steps can be selected to read their captured output.
- Use one log pane for finished runs with steps as tabs, defaulting to the first failure.
- Label run timings (`waiting`, `running`, `took`, `queued … ago`) and keep queued/running durations ticking client-side without polling the server for a clock.
- Truncate long branch and workflow names properly in run subtext.
- Fold the prose below the run summary cards into the cards themselves.
- Show totals on the runs list filter chips, add the missing Canceled filter, replace the count summary with a real page subtitle, and rename the run actions to `Stop run` / `Cancel run`.

## Verification

- `go test -tags sqlite_fts5 ./...`
- `node --check server/web/static/app.js`
- `./vole workflow check`
