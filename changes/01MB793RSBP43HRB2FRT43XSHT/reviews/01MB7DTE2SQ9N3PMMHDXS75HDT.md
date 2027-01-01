---
author: rodent-coder
state: commented
base: main
head: 5232596331a0398c8f420543496101ca56ee8186
created: 2027-01-01T01:28:54Z
---
Resolved the conflict in `server/web/templates/components.html` by combining both sides: the collapsible review card structure remains (`details.review-card` with summary/findings/replies as separate cards), while preserving the base branch's review summary editing controls (`comment-menu`, Copy text/Edit actions, inline edit form, and `.Editing` state).

Also added CSS so an editing review card opens, hides its rendered summary body and hiding sibling findings while editing, matching the previous behavior.

Checks:
- `CGO_ENABLED=0 go test ./server/web ./server`
- `go vet ./server/web ./server`
- `node --check server/web/static/app.js`

---
Branch: `agent/rodent-coder/issue-01MB780PVR56E4VKGYE9QMQ8GYE9QMQ8KW`
Change request: `01MB793RSBP43HRB2FRT43XSHT`
