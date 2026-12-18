---
author: keenan
created: 2026-12-18T21:12:21Z
reply_to: ""
---
## Recommendation

Adopt Paca secret mounts for **job execution** (runner jobs and local `vole workflow run`) in a first step, while keeping Vole's repository secret store, lease delivery, workflow syntax, ACLs, and log redaction unchanged. Keep `.vole/images` build/step secrets rejected for now. Keep the macOS warm pool for jobs without secrets; for jobs with secrets, disable the pool/copy-in path and cold-boot until Paca offers a post-claim mount that does not enter an idle slot or snapshot.

### Workflow contract and backward compatibility

- Keep the existing `secrets:` syntax and environment-variable contract. Each declared name is still the variable a step reads.
- Keep rendering the same `export NAME='value'` file and the same guest path, `/run/vole/secrets.env`, sourced before each step by `execute.StepScript`. No new file-based workflow syntax or expressions layer; `/run/vole/secrets.env` remains an implementation detail.
- Missing-secret behavior stays the same: the variable is left unset and the runner writes the existing note to the log. If no values were delivered, do not pass `--secret`.
- The only observable change is that `secrets.env` becomes a read-only mount instead of a file in the writable `/run/vole` share. A step that tried to modify `secrets.env` will now fail; modifying it was never part of the documented contract.

### Source of values

Keep Vole's repository secret store and lease as the source of truth. Do **not** use the `paca secret` host store, `store:`, `env:`, or `command:` providers for repository secrets.

- Vole already owns per-repository ACLs, versioned lease records, rotation, audit, and log masking. A runner-local Paca store would duplicate storage, require syncing and rotating values on every runner, let secrets outlive the job/lease, and bypass repository ACL checks.
- `env:` puts values in the runner process environment, and `command:` adds shell execution and possible logging paths. Neither is needed.
- The runner (and local run) writes the rendered `secrets.env` to a mode-`0600` file in a private mode-`0700` temporary directory **outside** `/run/vole`, then starts Paca with:
  `--secret vole-secrets=file:<host-path>,target=/run/vole/secrets.env`
  Use the same secret id and target for runner jobs and local runs. Delete Vole's host temp file after `paca create` succeeds (and on every failure/cancel path). Paca stages its own `0600` copy outside the run directory and cleans it on stop/rm/gc. Secret values never appear in argv, environment, logs, or run records.

This is the minimal adoption from the issue: it preserves workflow syntax and redaction while moving the guest copy behind Paca's read-only mount, staging, cleanup, and snapshot/commit exclusions.

### Runner, local runs, and warm pool

- Extend the executor `Spec`/Paca backend so the backend receives the host source path and guest target and emits `--secret` only when there are delivered values. Keep `SecretsFile`/`StepScript`/`SecretsEnv` behavior unchanged from the step's point of view.
- Local `vole workflow run` should use the **same** mount path, id, target, read-only semantics, and cleanup as a runner. It is just another caller of the same executor `Start`.
- For a secret-bearing macOS job, Vole must set `usePool=false` and `copyShares=false` so it cold-boots with live shares and the Paca secret mount. Jobs without secrets keep the existing pool/copy-in behavior.
- Do not ask Paca to attach secret mounts to a pre-booted pool lease for this change. A pre-booted slot cannot gain a new virtiofs device, and attaching secrets to a claimed slot risks entangling them with pool/snapshot state that Paca intentionally keeps secret-free. If cold-boot cost for secret-bearing macOS jobs becomes material, open a separate Paca CR for a post-claim mechanism that never enters the idle slot or snapshot; measure first.
- On Linux/macOS/Windows hosts, surface Paca's `--secret`/create error without including the source value, remove the VM and host temp file, and fail before any step runs. Do not fall back to the old writable-share path.

### Image builds

Keep rejecting `build.secrets` and step `secrets` in `.vole/images` for now, and do not wire `--secret` through the executor's create/exec/commit build path in this change.

- Vole builds image definitions itself rather than calling `paca build`, and the `.vole/images` format has no binding from a Pacafile secret id to Vole repository secret names/targets.
- More importantly, Vole's prepared-image cache is keyed by the definition digest, which is shared across jobs and does not include secret versions or values. A secret-dependent build would need secret names and versions in the cache key, invalidation when a value changes, and a decision about reuse across missing values; otherwise a cached image built with one job's secret could be reused for another job.
- Even with a read-only mount, a build step can copy a secret into the guest filesystem and then into the committed image. That needs an explicit trust/warning policy and is a separate design.
- If build secrets are wanted later, track them separately: explicit mapping to repository secrets, secret version identity in the image cache key, read-only mounts through the build guest, and clear documentation that copying a mounted value into the image still bakes it in.

### Cleanup, rotation, read-only, and trust

- **Rotation:** every job attempt and local invocation renders a fresh file from the values delivered for that attempt (or read from the store for a local run). The next attempt picks up a rotated value; Vole's lease version records are unchanged.
- **Read-only:** Paca mounts the staged value read-only and links or bind-mounts the target. The guest cannot modify the host-side secret file. As with today, every process in the job VM can read the target; Paca does not provide in-guest per-process access control.
- **Cleanup:** Vole removes its temporary host secret file after successful start and on failure, cancellation, or lease loss. Paca removes its staging on stop/rm and `paca gc` handles crash leftovers. A normal runner stop/remove and Vole's startup `Reconcile` should leave no stale Vole secret temp directories or stale `vole-*` VMs.
- **Documentation:** state clearly in workflow and runner docs that mounted secrets are readable by all processes in the job VM, remain subject to Vole's best-effort log masking only, and are not masked if copied into artifacts, sites, or release files. Also document that secret-bearing macOS jobs skip the warm pool.
- **No trust-model change:** repository secret ACLs, lease version records, runner authorization, and Vole log redaction remain as they are. The existing bot credential file is outside this decision and can be considered for the same mount path separately if desired.

### Implementation and test plan

1. Update `execute.Spec` and the Paca executor to pass the host secrets file via `--secret <id>=file:<path>,target=/run/vole/secrets.env`; skip `--pool` and copy-in for secret-bearing jobs; remove temp files on all paths; keep `StepScript` and `SecretsEnv` unchanged.
2. Update `ci/agent` and local `vole workflow run` to write the secrets file outside the shared `/run/vole` directory, stop placing `secrets.env` in the shared/copy-in share, and keep the run directory only for the event and bot credential.
3. Update `docs/workflows.md`, `docs/runner.md`, and relevant executor comments for read-only mounts, pool bypass, cleanup, and the image-build limitation.
4. Fake-Paca CLI tests: assert the `--secret` flag and target; assert no `--pool`/copy-in share for secret jobs; assert no flag when all delivered values are absent; cover create failure, cancellation/lease-loss cleanup, read-only target handling, and that secret values are absent from arguments and error text. Cover local runs taking the same path.
5. Live smoke tests on Linux and macOS runners: a declared secret is readable as its environment variable in a step; printing it is masked as `***`; writing the mounted file fails; a missing secret stays unset with the existing note; updating the repository secret is seen by the next run; after stop/rm no host staging remains; and a secret-bearing macOS job does not claim an idle pool slot.
