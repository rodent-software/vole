---
author: keenan
created: 2026-11-02T18:38:31Z
reply_to: ""
---
Slice 2 is up for review as #156 (`01M6ERWF81FG1WF4GE2T0HZ12C`): the `secrets:` field, delivery at lease time, the missing-name warning, `{name, version}` in the attempt record, and local-run parity.

It covers these checkboxes in `## Scope`:

- `secrets:` with name validation, pinned on the run row beside `Env`.
- Lease-time resolution in `server/ssh/runner.go`, values in the reply and out of the queue.
- `/run/vole/secrets.env` written by the runner and sourced before each step; `vole workflow run` does the same.
- The absent-and-unreadable warning line.
- `docs/workflows.md`, `docs/reference/workflow-reference.md`, and the `/run/vole` paragraph in `docs/runner.md`.

Two things moved earlier than the slice plan had them, because they became true with this change: the two trust statements (a runner can read what it is given; approving a tip grants its workflow the repository's secrets) are now in `docs/runner.md` and `docs/accounts-and-access.md`. Masking stays in slice 3, and the reference page says plainly that a step which prints a secret writes it to the log — that sentence is what slice 3 replaces.

A value over 128 KiB is refused when it is stored rather than at lease: the name rule and the limit live in `ci` now, so the store and the workflow cannot disagree about either.
