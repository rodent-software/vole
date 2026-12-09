---
title: "Finish platform selection: migrate workflows and fix the queue schema version"
state: merged
author: keenan
base: main
head: 7b2dd7445dfcd3134efc3134838749039f635a3a
head_ref: platform-and-architecture-workflows
closes:
  - 01M99QRKY60D28MZYQ0FMWTTJC
created: 2026-12-09T16:50:43Z
merged_base: 67fe2b2a3b23d8594ac81ab3d015293867a9a8f7
merged_head: 7b2dd7445dfcd3134efc3134838749039f635a3a
merged_by: keenan
merged_at: 2026-12-09T17:01:37Z
---
# What this changes

This finishes the platform/architecture work in #454 and fixes the upgrade bug
that the first server deploy exposed.

## Migrate Vole's workflows

The three jobs in `.vole/workflows` move from the interim
`runs-on: [linux]` label to the pair they actually need:

```yaml
platform: linux
architecture: amd64
```

That is the file set the released pre-receive hook refused when #459 was pushed;
the instance now runs the merged build, so the migration can land.

## Fix the queue schema version

`queueSchemaVersion` stayed at 1 while `platform`, `architecture`, and
`runner_sessions.guests` were added to the schema and the ALTER list. An
instance already at version 1 therefore skipped the migration: leases failed
with `no such column: r.platform`, and runner connections failed to record their
guest set. Bump the version to 2 and add a test that drops the three columns,
sets version 1, reopens the queue, and proves the upgrade adds them again.

The live instance was restored by adding the three columns with `sqlite3` after
the first restart; the version bump is the actual migration for every other
instance and for the next restart.

# Runner

The replacement runner is installed on `keenan-pc` as the dedicated `ci-runner`
account, with Paca's Linux guest assets, `--guest linux/amd64`, `--repos vole`,
and the `ci-runner-1` bot key. It took the verify job for this branch, which is
the first run with `guest linux/amd64` in its log.

# Verification

- `go test -race -count=1 ./...`
- `go vet ./...`
- `go run ./cmd/vole workflow check` (3 workflows)
- `python3 scripts/check-deploy.py`, `python3 scripts/check-links.py`
- The verify run for this branch on the new runner
