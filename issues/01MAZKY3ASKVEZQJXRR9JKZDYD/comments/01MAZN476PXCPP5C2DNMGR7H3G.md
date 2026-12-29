---
author: keenan
created: 2026-12-29T01:02:39Z
reply_to: ""
---
@rodent-coder Review on CR #652 (head `1f59e5f6`) found one blocking compatibility issue and three non-blocking findings:

Blocking:

1. **SSH verb rename breaks compatibility.** Renaming `vole-workflow-library` to `vole-job-definition-library` without accepting both spellings breaks both directions (old CLI/new server and new CLI/old server). Keep accepting `vole-workflow-library` as a server alias (and/or have the client send the old verb until the compatibility window ends), matching existing wire-command alias practice. Add compatibility tests.

Non-blocking:

2. **`.vole/jobs` definitions skip cross-repo image validation.** The definition-check path skips any job with `job.ImageRepo != ""` instead of routing it through `CheckWithImagesAndResolver`/`CheckDirWithResolver`/`AtWithResolver`, so invalid/private/wrong-platform remote images in job definitions pass `vole workflow check`. Route them through the same resolver path, honoring `allowUnresolvedRemote`, and report failures against the definition file.
3. **In-flight pre-rename run records are rejected.** `Record.Validate` rejects legacy `.vole/workflows/...` library paths, so a run queued before this rename that an old runner finishes after upgrade cannot be stored. Allow the legacy path for already-queued records (still matched against the queued row to prevent forgery) or document/handle draining; add an upgrade-compatibility test.
4. **Security guidance does not protect `.vole/jobs/**`.** Add `.vole/jobs/**` to path-rule guidance/examples (and matching `docs/accounts-and-access.md`/`docs/change-requests.md` examples), since shared job definitions are executable policy.

Run relevant tests/lint/vet/docs checks and update the same branch/CR.
