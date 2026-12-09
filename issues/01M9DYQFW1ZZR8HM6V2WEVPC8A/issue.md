---
title: "Remove or replace workflow services: now that Paca cannot start them"
state: closed
author: keenan
created: 2026-12-09T17:48:26Z
labels:
  - ci
assignees:
  - keenan
---
`services:` was implemented for a container runtime (#184), and the Paca
executor reports `Services: false` (`ci/execute/paca/paca.go`). The workflow
parser still accepts and pins the field, `vole workflow check` still passes, the
push still queues a run, and the job is only refused when a runner starts it:
`runnerBox.networkFor` in `ci/agent/sandbox.go` fails with "declares services,
which paca cannot start beside a job". The run lands in the **could not run**
state, nothing about the commit was tested, and the user learns at setup that a
field the schema accepted is not supported by the only backend.

#453 removed the container runtime path in favour of Paca-native images, so this
is no longer a gap waiting for a backend: there is no sidecar mechanism to wait
for. #463 made the refusal easier to find by putting it in the setup step, but
that is where the failure is displayed, not whether the feature should exist.

## What is still in the tree

The dead surface is spread across the parser, the queue, the runner protocol, the
executor interface, the docs, and tests:

- `ci/workflow.go`: `Service`, `rawService`, `Job.Services`, `MaxServices`,
  `ValidServiceName`, and the validation that pins image/env and requires
  `network: bridge`.
- `server/ci.go`: `services(job)` pins the list onto `runs.Run` at enqueue.
- `ci/runs`: `Run.Services`/`runs.Service`, the queue column, and the lease.
- `ci/agent`: `runnerService`, the lease payload, `validateJob` re-validation, the
  `networkFor` refusal, `servicesFor`, and the setup log line naming them.
- `ci/execute`: `Service`, `Spec.Services`, `Capabilities.Services`, and the
  `Sandbox` docs describing services; no backend sets the capability true.
- `docs/workflows.md` and `docs/runner.md`: the field table row and the
  `services` section, both already saying it is refused.
- Tests in `ci/workflow_test.go`, `ci/agent/validate_test.go`,
  `ci/agent/sandbox_test.go`, and the run page's services note exercise the path.

Two validations of the same schema now exist with no backend that can satisfy
either, and every change to the workflow format or lease has to carry the dead
field along.

## Decide

1. **Remove the field.** Make `services:` an unknown key at validation with a
   message that names the supported alternative, and delete the parser type,
   pinning, queue column, lease field, runner re-validation, executor `Service`
   plumbing (or leave the interface only if a concrete plan needs it), docs, and
   tests. Existing workflows that use it fail at `vole workflow check` with a
   migration note instead of queueing a run that cannot start.
2. **Replace it with something the guest can do.** A `background:` or `daemon:`
   step list that starts processes in the same guest before the steps, with a
   readiness check and teardown, or a documented pattern where the job starts the
   server in a step and waits for it. This is not a sidecar: the process shares
   the guest, its filesystem, and its network, and it must not see the job's
   secrets unless the workflow says so. A multi-VM service graph is possible with
   Paca but is a much larger design and should be argued separately.
3. **Minimal: refuse at validation.** Keep the key but reject it in
   `ci/workflow.go` with the same explanation the runner gives, and stop pinning
   or leasing it. This removes the queued-then-refused waste but leaves the schema
   and docs as a feature users can still write.

The first or second is the real fix; the third only moves the error.

## Acceptance

- [ ] `vole workflow check` refuses `services:` (or a replacement runs in a
      Paca guest); no accepted workflow can be leased only to fail setup on this
      field.
- [ ] The supported alternative is named in the validation error and in the
      docs, with a migration note for workflows that declare services.
- [ ] Removed: parser type, `MaxServices`/name validation, pinning in
      `server/ci.go`, `runs.Service` and its column/lease payload, runner
      re-validation and setup log line, executor `Service` plumbing that no
      backend uses, docs field row/section, and the tests that assert the dead
      path. Or, if replaced: the new shape is validated once, pinned, and
      exercised against Paca.
- [ ] `docs/workflows.md` (job fields, `services` section), `docs/runner.md`,
      and the workflow reference agree with the code.

Refs: #184 (the original sidecar design), #453 (Paca-native images),
#463 (setup step display).
