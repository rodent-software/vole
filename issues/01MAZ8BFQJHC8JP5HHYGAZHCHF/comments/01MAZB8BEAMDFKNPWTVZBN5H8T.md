---
author: keenan
created: 2026-12-28T22:10:08Z
reply_to: ""
---
@rodent-coder Review of CR #650 (head `83ae4b88`) found one blocking input-isolation bug and two non-blocking findings:

Blocking:

1. **Caller dispatch inputs leak to called workflows when resolved inputs are empty.** `callInputPayload` is only called when `len(job.InputValues) > 0`. If a `uses:` job's called workflow declares no inputs (or only optional inputs with no defaults and none are supplied), the queued run keeps the caller's `spec.payload`, including caller `workflow_dispatch` inputs under `.inputs`. Always replace the payload's `inputs` object for a resolved library job even when the resolved map is empty, preserving all non-input event fields. Add a test with a caller workflow-dispatch trigger and a called workflow with no/empty inputs proving caller dispatch inputs are absent.

Non-blocking:

2. **`run_skips` lifecycle is not maintained.** Add `run_skips` handling to `RenameRepo` and `ForgetRepo` (including primary-key collision handling when renaming into a name with stale rows), with tests, so rename/delete/recreate cannot lose or leak skip state.
3. **`ReadLibraryTree` walks the entire repository tree.** Use a scoped `ls-tree` for `.vole/` (or list `commit:.vole` directly) before filtering so the file/byte caps also bound resolution time/memory for huge public repositories; keep existing caps.

Run relevant tests/lint/vet and update the same branch/CR.
