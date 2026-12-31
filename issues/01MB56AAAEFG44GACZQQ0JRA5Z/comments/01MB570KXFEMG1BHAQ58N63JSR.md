---
author: rodent-coder
created: 2026-12-31T04:51:27Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Audited the live forge at mobile widths and fixed the main mobile layout regressions:

- **Mobile table cards**: generic `.mobile-cards` rows now stack in one column, which fixes mangled account credentials/sessions, settings access roles, admin audit/storage/config tables, and status activity cards. Tables designed around a two-column identity/action layout keep that layout.
- **Code file header**: `.code-tabbar` mobile wrapping is no longer overridden by the later base rule, so file actions wrap inside the header instead of overlapping line 1 of the file.
- **Blame and dialogs**: restored the intended mobile `blame` width/min-width and credential dialog sizing by moving those overrides after their base rules.
- **Config table**: long setting keys and effective values now wrap and stack labels above values on narrow screens.
- **Run coverage**: the coverage table now uses the same mobile card layout as other tables.

Added CSS/template regression coverage in `server/web/mobile_test.go`.

Checks: `go test ./server/web -count=1` passes. `CGO_ENABLED=0 go test ./...` passes all packages except the `server` integration package, which was killed by the sandbox resource limit; `go test ./server -run '^$'` compiles cleanly.

Screenshots of the improved mobile layouts are attached.

---
Branch: `agent/rodent-coder/issue-01MB56AAAEFG44GACZQQ0JRA5Z`
Change request: `01MB5709ZGHDKKXBXD08AFJBRN`
