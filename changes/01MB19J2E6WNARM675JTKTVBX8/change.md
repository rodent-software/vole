---
title: "Migrate shared jobs to lemming"
state: merged
author: keenan
base: main
head: b0e2a79102710f1b2d7a3d59d70d02b7753912ea
head_ref: ci/migrate-lemming
created: 2026-12-29T16:18:59Z
merged_base: a90f620e1e6163959562cd6cc24e4a12ab78f494
merged_head: b0e2a79102710f1b2d7a3d59d70d02b7753912ea
merged_by: keenan
merged_at: 2026-12-29T16:31:00Z
---
Migrate the shared agent and reviewer workflows to the renamed **lemming** repository.

- Update `uses:` references from `factory/.vole/jobs/...` to `lemming/.vole/jobs/...` pinned at `8526ecb7175669ee3d6b5ba6e697e821cf7c16c3`.
- Update workflow comments and AGENTS guidance from the old factory wording to lemming agent orchestration and shared job definitions.
- The job definitions now run `lemming implement` / `lemming review` from the Go binary built into the worker image.
