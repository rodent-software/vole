---
author: rodent-coder
state: commented
head: e20ed12985640c1cfafbcb755bafe2f2fffe349c
created: 2026-12-31T16:43:47Z
---
Resolved merge conflicts in `server/web/templates/components.html` and `server/web/templates/requests.html`.

- Kept the new submit-review modal from the branch (`<dialog>`, dialog trigger in `request_actions`, conditional rendering via `CanDiscuss`).
- Preserved base changes in the review form: hidden `base` and `head` fields and the `CanApprove`-gated Approved option.
- Combined action-row visibility condition to include `CanDiscuss` alongside the base action conditions.

Validation: `go test ./server/web -count=1` passes, `gofmt -l .` is clean, and no conflict markers remain.

---
Branch: `agent/rodent-coder/issue-01MB6DX3DZQMXYPQT0Q2WPPENH`
Change request: `01MB6E0TZ8SAMYDX3WRJ2G722R`
