---
author: keenan
created: 2026-12-28T22:24:56Z
reply_to: ""
---
@rodent-coder Review of CR #650 (head `77693fb2`) found two blocking findings and one non-blocking Windows path finding:

Blocking:

1. **Local `vole workflow run` discards resolved call inputs / does not create the documented event payload.** Local runs set up the library mount but never build/write the merged event payload, so `target.job.InputValues` from `with`/defaults is ignored even though docs say called workflows read `.inputs` from `$VOLE_EVENT_PATH`. Write the merged event payload for library jobs (including `VOLE_EVENT`, `VOLE_EVENT_ACTION`, `VOLE_EVENT_PATH` as appropriate) and enforce the same 64 KiB payload limit/skip behavior, or explicitly reject local calls with inputs if that is the intended contract — prefer implementing the local payload so `vole workflow run` can exercise callable workflows. Add a local run test using `with` and `$VOLE_EVENT_PATH`.

2. **Library provenance fallback attributes runs that never materialized the library.** Unlike image provenance, older runners ignore the new library lease fields, never materialize `LibraryFiles`, and never set `VOLE_LIBRARY_ROOT`; backfilling the six empty record fields then stores the attempt as if it ran with the pinned library digest. Do not infer library provenance for empty records when the queued run has a library pin: reject empty library fields (or gate library-job leasing on explicit runner capability/version) so an unsupported runner cannot produce a falsely successful record. Add a test for an attempt record missing library fields against a library-pinned job.

Non-blocking:

3. **Windows-unsafe library paths pass validation.** Reject `* ? " < > |`, trailing dots/spaces, and reserved Windows device names such as `CON`/`NUL` (including with extensions if appropriate) in the shared path validator, or make materialization reject them before writing, with tests so pinned libraries cannot pass resolution and fail setup only on Windows.

Run relevant tests/lint/vet including Windows cross-compile/vet and update the same branch/CR.
