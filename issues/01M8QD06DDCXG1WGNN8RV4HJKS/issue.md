---
title: "Reduce write contention on the instance database"
state: closed
author: keenan
created: 2026-11-30T23:35:19Z
labels:
  - ci
assignees:
  - keenan
---
The instance keeps every authoritative row in one SQLite file, so the server, the
push hook, and sshd's key lookup all share its single writer. Several things make
that shared slot worse than it has to be:

- Each store opened the file with its own pragmas. `forge/access`, `forge/channel`,
  `forge/secret`, `core/lfs`, `forge/index` and `ci/runs` did not use
  `_txlock=immediate`, so a transaction that read and then wrote could be refused
  with `SQLITE_BUSY` immediately, without the busy timeout ever applying.
- The pre-receive hook opened every store with the *writer* open, which runs each
  store's schema code inside a push. `runs.Open` dropped and rebuilt the
  `runs_once` index on every open, over a run table that is never pruned, while the
  server might be committing a lease.
- Page-view tracking wrote a row to `instance.db` on every successful HTML GET, so
  reading the instance contended with CI for the write lock.

This issue covers three changes on one branch:

1. Open every database through one package (`internal/sqlstore`) with WAL,
   `synchronous=NORMAL`, and immediate write transactions; add a retry for the
   write transactions that only touch the database.
2. Give the push hook read-only handles, and apply the queue schema once per
   database (recorded in `schema_versions`) instead of on every open.
3. Remove page-view tracking completely.

Acceptance: a push to a protected branch in a CI repository performs no DDL and
no schema write; reopening the queue leaves SQLite's `schema_version` unchanged;
an old unversioned queue upgrades correctly and still admits two occurrences of
the same job; a read-only handle refuses a write; and there is no page-view code,
table write, status-page section, or documentation left.
