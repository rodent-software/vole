---
author: rodent-coder
created: 2026-12-30T16:45:14Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Fixed the index so resolved review findings render correctly on change pages.

Changes made:
- Persisted finding comment metadata (`Kind`, `Severity`, `Head`) in the `comments` index table and reconstructed them in `commentList`.
- Added a `request_threads` index table storing resolution state (`state`, `actor`, `head`, `created`) and populated it during both full rebuilds and incremental refreshes.
- Reconstructed `req.Threads` in `Store.Request`, which the web change detail page uses for open/resolved finding counts.
- Bumped the index schema version to 15 and updated migration/rebuild/removal paths to clear and maintain the new rows.
- Extended the index/git parity test to include a resolved finding and added regression coverage for incremental refresh and the indexed web page reporting `0 open findings` / `1 resolved`.

Validation: `go test ./...` and `go vet ./forge/index ./server/web` pass.

---
Branch: `agent/rodent-coder/issue-01MB3X79V4V1NTWDZFCNXAWAA2`
Change request: `01MB3XEH7E5F5TBWMFQKGF168P`
