---
title: "Reusable workflows from pinned public library repositories"
state: closed
author: keenan
created: 2026-12-28T21:19:25Z
assignees:
  - rodent-coder
---
## Goal

Let a workflow job call a reusable workflow definition from another repository at an immutable commit, while the run remains a normal run of the **calling repository**. This is the next step after shared images (#648) so the factory can live in one library repo and repos consume it without copying workflow/script files.

## Syntax

Caller job (single-job reusable workflow v1):

```yaml
jobs:
  review:
    uses: factory/.vole/workflows/reviewer.yaml@<full-40-char-commit-sha>
    with:
      model: deepseek/deepseek-flash
    secrets:
      DEEPSEEK_API_KEY: DEEPSEEK_API_KEY
```

Called workflow file in the library repo:

```yaml
version: 1
on:
  workflow-call:
    inputs:
      model:
        type: string
        default: deepseek/deepseek-flash
    secrets:
      DEEPSEEK_API_KEY:
        required: true
jobs:
  review:
    name: Review the change
    guest: linux-amd64
    image-file: agent
    runs-on: linux-kvm
    network: bridge
    timeout: 45m
    acts-as: rodent-reviewer
    secrets: [DEEPSEEK_API_KEY]
    steps:
      - run: bash "$VOLE_LIBRARY_ROOT/.vole/agents/review.sh"
```

Rules:

- `uses:` is a job-level string `repo/.vole/workflows/<file>.yaml@<40-char-lowercase-commit-sha>`. Ref must be an exact full commit SHA; reject branches, tags, short SHAs, URLs, traversal/subdirectories, and malformed repo names.
- Inputs are literal typed values (reuse the existing workflow-dispatch input schema/limits where practical; no expressions). Caller `with:` values are validated against the called workflow's `on.workflow-call.inputs`, including required/default rules; unknown inputs are rejected. Inputs are exposed to the job the same way dispatch inputs are (event/inputs data, not shell interpolation).
- Secrets use explicit `alias: SOURCE_SECRET_NAME` mappings. Called workflow declares required/optional secret names; caller must provide every required one and may not pass undeclared names. Only caller-repo secrets are used; no implicit `inherit`, no library-repo secrets, no shared/instance secret scopes in this issue. Secrets are exposed under the called workflow's declared alias name (e.g. `DEEPSEEK_API_KEY`) and names/sources appear in records/UI, never values.
- V1 callable workflows must define exactly one job under `jobs:`. They may not define triggers other than `on.workflow-call`, top-level/job `concurrency`, or nested `uses:` calls. Caller jobs using `uses:` may contain only optional `name`, `uses`, `with`, and `secrets` (no `steps`, `image-file`, `runs-on`, `needs`, etc.). Reject unknown keys with strict decoding.
- Inside a called workflow, local references such as `image-file: agent` resolve relative to the **library repo at the same pinned commit** (`.vole/images/agent.yaml`), not the caller repo. Cross-repo image mappings remain supported. Resolve/validate the called workflow, its local image/file references, inputs, secrets, and platform/guest before queueing.

## Read-only library checkout

- Materialize the pinned library commit's `.vole/` tree read-only for the job and expose its absolute path as `$VOLE_LIBRARY_ROOT`. The caller repository remains the normal working directory/checkout (`/workspace`).
- Preserve executable bits for library scripts; make the materialized tree read-only (no write credentials, no git metadata/secrets). Set a strict file-count and total-byte cap and reject traversal/control characters in paths. Add `VOLE_LIBRARY_ROOT` to the reserved env vars so workflows cannot override it.
- If no library is referenced, do not set `VOLE_LIBRARY_ROOT` and keep existing jobs byte-for-byte behavior including records/caches.
- Server-side resolution must pin the exact library repo/commit/path, workflow blob/digest, and materialized library files/digest in the queued job so later library commits cannot affect it. The runner must not re-resolve a ref. Record provenance in run records, setup output, `vole run show`, and the run page (library repo/path/commit alongside resolved image/identity/secrets names).

## Authorization and security

- Follow the public-only model from shared images: remote library workflows are resolved from public repositories only, anonymously, in every path (push, event, dispatch, combined result, Allow CI, reconciliation). Missing/private/inaccessible sources return the same non-disclosing error; skip only the affected job(s) and preserve the image-skip/dependent/landing-gate behavior.
- The called workflow runs with the caller repo's event, concurrency, permissions, runner labels, and secrets. The server still checks `acts-as`'s role in the caller repo and renders only explicitly mapped caller secrets into the job.
- No cross-repo writes or library credentials are exposed to the job.

## CLI, validation, tests, docs

- Update workflow parsing/validation, `vole workflow check` resolution (validate remote callable workflow, inputs/secrets, local library image refs), pre-receive validation (accept well-formed remote `uses:` syntax; resolve on server at queue time), queue/lease/runner/record schemas, and local `vole workflow run` behavior (resolve via remote where available or fail clearly rather than ignoring `uses:`).
- Add tests covering: valid call with inputs/defaults/secrets and pinned library image/script materialization; exact commit pinning and wrong-commit bytes; rejection of mutable refs, traversal, unknown caller/called keys, missing/unknown/extra inputs and secrets, multi-job or nested callable workflows, trigger/concurrency in callable workflows, private source denial, path/limit validation, reserved env; runner/materialization read-only + executable bits; legacy jobs unchanged; per-job skipping and landing gate; provenance display; CLI check.
- Update `docs/workflows.md`, `docs/runner.md`, and relevant guides with syntax, pinning, security model, library limits, and example. Note non-blocking accepted follow-ups from #648 if relevant: `file://host/...` non-local host handling and `workflow check` config fallback wording.

## Scope

Do not implement multi-job reusable workflows/outputs/needs, nested reusable calls, mutable/tag refs, auto-updating pins, private library sources, shared secret scopes, or shared policy references in this issue. Do not edit `.vole/**` or `AGENTS.md` unless strictly required.
