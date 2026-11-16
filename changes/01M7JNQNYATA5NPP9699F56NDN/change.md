---
title: "Merge release channels into the account database and rename it instance.db"
state: merged
author: keenan
base: main
head: 529a84575560f6353790232716933a07b1edb821
head_ref: instance-db
closes:
  - 01M7JN2AJQMSVWQ1D9JJ1MMHV6
created: 2026-11-16T17:16:03Z
merged_base: 262e516e838cfc4b16b5d00fd98d5e4ef135aa85
merged_head: 529a84575560f6353790232716933a07b1edb821
merged_by: keenan
merged_at: 2026-11-16T17:32:28Z
---
Closes the request in #289.

## Why

Five SQLite files, one of which did not earn its place. Release channels were in
`channels.db` only because they were added next to the derived index; once the
channel table became authoritative source state, the reason for a separate file
disappeared. Everything left in the account database is authoritative state that
has to be restored together, and channels are now that.

The other three stay separate, and the file now says why: `index.db` is derived
and rebuilt wholesale, `runs.db` is the busiest writer, `secrets.db` is ciphertext
whose key lives outside it. SQLite isolates a file, so the file *is* the boundary.

## What changed

- `data/users.db` is `data/instance.db`; `Config.UsersDB` is `Config.InstanceDB`
  and `VOLE_USERS_DB` is `VOLE_INSTANCE_DB`. The channel table is created in that
  file, and `channel.Open` refuses to create it.
- The migration is manual, as agreed. `checkDatabases` refuses to start when
  `data/users.db` is still in place instead of creating an empty database beside
  it, and names the file to move, with its `-wal` sibling. It also refuses a stray
  `data/channels.db` and gives the two-line `sqlite3` recipe for rows somebody
  wants to keep. `vole admin init` runs the same check, because init is also an
  upgrade path.
- `Config.Databases` is now the one list: `TightenSecrets`, the hook plumbing, and
  the new admin commands read it. `TightenSecrets` no longer spells out five
  triples of `-wal`/`-shm` paths.
- `vole admin db list` prints each file and what an operator has to do about it;
  `db check` runs `PRAGMA quick_check` (including on the sealed store, without its
  key); `db backup <dir>` writes every authoritative database with `VACUUM INTO`
  at 0600 and skips the derived index. `account backup <path>` now points at the
  new command. The three commands are local-only, like `gc` and `index`.
- Docs: the instance-data inventory, backup and restore procedure, the new
  "Upgrade to the instance database" section, the packaging upgrade steps, and
  the regenerated CLI reference.

## Tests

New: `TestChannelsShareTheInstanceDatabase` (a channel round-trips through a
restart and creates no `channels.db`), `TestRefusesALegacyDataLayout` (both
startup refusals, and `init` refusing to make a second account database),
`TestOpenRequiresTheInstanceDatabase`, `TestDBBackupWritesEveryAuthoritativeDatabase`,
`TestDBRejectsAnUnknownCommand`.

## Verification

`vole workflow run verify` passed locally, including `gofmt`, `vet`, the license
and link checks, the generated-CLI-reference check, and the race suite. Also
exercised by hand on a throwaway instance: `admin init`, `db list`, `db check`,
`db backup`, and both refusal messages.

## Note for the instance running this forge

This forge is on `main`, and its data directory may hold `users.db` and a
`channels.db` from the two commits that landed today. Deploying this change means
running the new section of `docs/operations.md` first: stop, move `users.db` and
`users.db-wal`, copy any channel rows, delete `channels.db`.
