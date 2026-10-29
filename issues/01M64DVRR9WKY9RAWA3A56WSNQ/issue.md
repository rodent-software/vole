---
title: "Remove the retired UI plan document"
state: closed
author: keenan
created: 2026-10-29T18:13:25Z
labels:
  - web
assignees:
  - keenan
---
## Why

`docs/ui-plan.md` was the working brief for the web surface, and it is now
winding down. The copy rules that still matter live in `AGENTS.md`, and keeping
a stale plan around invites drift because it is no longer part of the everyday
workflow.

## Scope

- Delete `docs/ui-plan.md`.
- Update the `server/web` package comment that points readers at it.
- Leave the implemented UI and the Copy rules in `AGENTS.md` unchanged.

## Acceptance criteria

- No repository file references `docs/ui-plan.md`.
- `gofmt`, `go vet ./...`, and `go test ./...` pass.
- The deletion lands as its own change request.
