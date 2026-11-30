---
title: "Keep the authoritative instance in one database"
state: merged
author: keenan
base: main
head: 1a9b383890c40885709804293cd3a75e775f06a0
head_ref: single-instance-database
created: 2026-11-30T20:54:16Z
merged_base: 12221a79f903723b8388c24ef6e1b850855e43b7
merged_head: 1a9b383890c40885709804293cd3a75e775f06a0
merged_by: keenan
merged_at: 2026-11-30T22:04:05Z
---
CI runs and sealed secrets now live in `instance.db`, so an instance has one authoritative database to back up and one derived index to rebuild. `runs.db` and `secrets.db` are gone.

What changed:
- `forge.Open` opens the CI queue and secret store from `instance.db`.
- Hooks and the SSH front door use the instance database for run credentials and required checks.
- `vole admin db list/check/backup` describe and copy one authoritative database; `index.db` remains derived and is skipped.
- `internal storage`, the backup/restore docs, and the runner/reference docs follow the new layout.
- The one-time migration was performed by hand on the rodent.software instance. There is no migration command, no legacy-layout check, and no migration section in the docs.

Verification:
- `vole workflow run verify` passes (format, vet, build, cross-builds, licenses, links, CLI reference, docs, race tests).
- On the live instance: `instance.db` and `index.db` both pass `vole admin db check`; row counts match the old stores (411 runs, 395 attempts, 425 logs, 11 live steps, 1 secret); HTTPS returns 200 and SSH `git ls-remote` works.
- The old `runs.db`, `secrets.db`, and the pre-migration `instance.db` are kept in `/var/lib/vole/backup-single-db-20261130T205221Z`.
