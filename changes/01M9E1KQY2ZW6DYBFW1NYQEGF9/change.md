---
title: "Remove workflow services"
state: merged
author: keenan
base: main
head: c1ed2aec845421272613f9b6450cfa2dcf1f5ddc
head_ref: remove-workflow-services
closes:
  - 01M9DYQFW1ZZR8HM6V2WEVPC8A
created: 2026-12-09T18:38:49Z
merged_base: f0af7ebe32c33381e9d68a84d31d74d075ae4af7
merged_head: c1ed2aec845421272613f9b6450cfa2dcf1f5ddc
merged_by: keenan
merged_at: 2026-12-09T18:47:47Z
---
Choose option 1 from the issue: remove the field instead of keeping a schema that
no backend can satisfy or growing a new background-process feature here.

`services:` was implemented for a container runtime. Paca is the only backend, it
reports `Services: false`, and its VM has no sidecar to start one in. The parser
still accepted the field, enqueue pinned it, the lease carried it, and setup
refused it, so a workflow that declared services queued a run that could not test
the commit.

The key is now a validation error at `vole workflow check` and at push. The
message names the migration: run the server in a step and wait for it, or build
it into the job's image. The parser keeps `services` only as a sentinel so the
refusal can explain that rather than reporting an unknown key.

Removed: the parser `Service`/`rawService` types, name and count rules, enqueue
pinning, the queue column and schema entry, the lease payload, runner
re-validation, the setup log line, executor `Capabilities.Services`, `Spec.Services`,
`Service`, `ServiceLogs` and the local-run plumbing, the run page note, and the
docs field row/section and tests for the dead path. The docs now carry the
migration note.

The queue schema moves to version 3. An upgraded database drops the column; a
fresh one never creates it. A migration test covers both the drop and the fresh
shape.

Verified with `vole workflow check`, `gofmt -l .`, `go vet ./...`, the full
`go test ./...`, and a race-enabled run of the touched packages.
