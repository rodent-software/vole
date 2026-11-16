---
title: "Merge the channel table into the account database and rename it instance.db"
state: closed
author: keenan
created: 2026-11-16T17:04:24Z
assignees:
  - keenan
---
The instance keeps five SQLite files: the account database (`users.db`), `index.db`, `runs.db`, `secrets.db`, and `channels.db`. Four of them differ for reasons that survive inspection: the index is derived and rebuildable, the run queue is the hottest writer, the secret store is ciphertext whose key lives outside it. `channels.db` does not. It is small, authoritative, written only when a person moves a channel, and already in every backup. It is in its own file only because it was added next to the derived index, and that reason stopped applying as soon as the channel table became source state.

The cost of the extra file is fixed but repeated: the database list lives in nine places (the config accessors, `forge.Open`'s open/close chain, `TightenSecrets`'s five path triples, two hook env plumbing files, gc, and the docs), so a sixth database is a nine-file change, and a `-wal` left out of a hardening list fails silently.

Scope:

1. Move the channel table into the account database. No data migration is needed: `channels.db` has never shipped in a release (only `v0.1.0-rc1` is tagged and the channel work landed after it), so an instance that has one is tracking main and can delete it.
2. Rename `users.db` to `instance.db`, and the accessor, hook environment variable, and backup command with it. Eight package comments already call this file "the instance database"; only the filename disagreed.
3. Put the list in one place: `Config.Databases()`, read by `TightenSecrets`, the hook plumbing, and a new `vole admin db backup|list|check`. `vole admin account backup` becomes `vole admin db backup <dir>` and covers every authoritative database, not only accounts.

Not in scope: merging `index.db`, `runs.db`, or `secrets.db`. Their lifecycles, write heat, and encryption differ, and SQLite isolates a single file, so the file boundary is the only boundary available.

The migration is manual, by decision. An instance upgrading from a release must move `data/users.db` to `data/instance.db` (taking `users.db-wal` with it) with the service stopped; Vole does not rename the file itself. It does refuse to start, and says what to move, when it finds `data/users.db` in place of `data/instance.db`, because creating a fresh empty account database beside the old one is the one failure that would look like success.

Acceptance: `go test -tags libsqlite3,sqlite_fts5 ./...` passes; `vole admin init` in an empty directory creates `data/instance.db`; `vole admin db backup <dir>` writes every authoritative database and skips the derived index; a release channel survives a restart in the merged file; `docs/cli.md` is regenerated.
