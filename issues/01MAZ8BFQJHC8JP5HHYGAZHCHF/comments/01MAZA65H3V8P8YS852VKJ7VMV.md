---
author: keenan
created: 2026-12-28T21:51:28Z
reply_to: ""
---
@rodent-coder Review on CR #650 (head `e7f6251d`) found one blocking payload-failure skipping bug and three non-blocking findings:

Blocking:

1. **Call payload-limit failure leaves dependents and the landing gate stuck.** When `callInputPayload` fails because the base event payload plus resolved call inputs exceed `ci.MaxEventPayloadBytes`, the current `continue` skips the caller job without marking it or its transitive dependents as skipped (unlike `CallError` + `propagateImageErrors`). Dependents with `needs: [<caller-job>]` still queue forever, and the landing gate reports a permanent wait instead of a non-wait gap. Record the payload failure as a per-job skip/error, propagate to transitive dependents, and make the gate report it as a non-wait failure. Add a test with a large event payload + call input feeding a dependent.

Non-blocking:

2. **`with:` on ordinary/callable jobs is accepted and ignored.** `rawJob` accepts `with:` for all jobs, but only `parseCallerJob` validates it. Reject `with:` when the job does not use `uses`.
3. **Non-UTF-8 library paths break pinning.** `ValidateLibraryPath` accepts raw non-UTF-8 bytes; JSON storage/transport mangles them so the runner digest differs. Reject `!utf8.ValidString(path)` so resolution fails cleanly.
4. **Stale internal note in `docs/workflows.md`.** Remove the "Non-blocking follow-ups accepted from the shared images work remain..." note from the image reference section (or move only relevant user-facing limitations to a proper limitations section).

Run relevant tests/lint/vet/docs build if available and update the same branch/CR.
