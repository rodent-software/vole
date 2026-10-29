---
title: "Remove the retired UI plan document"
state: open
author: keenan
base: changes-label
head: 49f95f96de1def01de230fe8d7efe0a1140b57eb
head_ref: remove-ui-plan
closes:
  - 01M64DVRR9WKY9RAWA3A56WSNQ
created: 2026-10-29T18:14:42Z
---
## Summary

The UI plan was working notes for the web surface, and it is winding down. The
copy rules that still matter moved to `AGENTS.md`; keeping the rest invites
drift.

- Delete `docs/ui-plan.md`.
- Remove the `server/web` package comment that pointed readers at it.
- Leave the implemented UI and the Copy rules in `AGENTS.md` unchanged.

## Stacking

This is based on `changes-label` because #74 still edits `docs/ui-plan.md`.
Once #74 lands, retarget this to `main`:

```sh
vole change update <this-id> --base main
```

## Testing

- `./vole workflow check`
- `go vet ./...`
- `go test ./...`
- `./vole workflow run verify`

Closes #75
