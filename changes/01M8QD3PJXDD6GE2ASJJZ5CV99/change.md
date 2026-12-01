---
title: "Give the instance database one write policy"
state: merged
author: keenan
base: main
head: 0a12642f6c01236d1fbd4ee06aaa2bd2283c6bf0
head_ref: instance-db-write-policy
closes:
  - 01M8QD06DDCXG1WGNN8RV4HJKS
created: 2026-11-30T23:37:14Z
merged_base: 1eac85526b68e855bbef356cfd8deffb44643481
merged_head: 0a12642f6c01236d1fbd4ee06aaa2bd2283c6bf0
merged_by: keenan
merged_at: 2026-12-01T00:44:19Z
---
Three commits, one purpose: give the instance database one writer policy, and take
the writes off the paths that should not have them.

## One write policy

`internal/sqlstore` is now the only place a database is opened. Every store gets
WAL, `synchronous=NORMAL`, and `_txlock=immediate`, and a `ReadOnly` mode for the
processes that only read.

The important fix is `_txlock=immediate`. A deferred transaction that reads and
then writes cannot upgrade after another writer commits: SQLite answers
`SQLITE_BUSY` immediately and never calls the busy handler, so `busy_timeout` was
not protecting `runs.RecordAttempt` or anything else that read before it wrote.
The retry helper covers the remaining immediate answers, and it is only applied to
functions that touch nothing but the database (`Enqueue`, `RenameRepo`,
`CancelSuperseded`, `RecordAttempt`, `SetRunCredential`).

`ARCHITECTURE.md` documents the policy and the one durability trade: a power loss
can drop the newest commits, but cannot corrupt the file.

## The push hook only reads

The pre-receive gate used every store's writer open. That ran migrations inside a
push, and `runs.Open` dropped and rebuilt the `runs_once` index every time — over a
run table that is never pruned. A push to a protected branch rewrote an index over
the whole run history while the server could be committing a lease.

`access`, `channel`, `lfs` and `identity` grew reader opens, the hook uses them, and
the queue's shape is now applied once per database with a `schema_versions` row
keyed by component (instance.db is shared, so `PRAGMA user_version` is not ours to
take). A version row without its `runs` table reads as unmigrated, which keeps the
"a deleted queue is rebuilt" behavior.

Tests: an old unversioned queue upgrades and the rebuilt index accepts two
occurrences of the same job; reopening a current queue leaves `PRAGMA
schema_version` unchanged; a read-only handle refuses a write and an empty instance
returns no queue.

## Page views are gone

The feature wrote a row to instance.db on every successful HTML GET. The package,
the middleware hook, the Admin card and table, the tests, and the documentation are
removed. The old `page_views` table stays in existing databases; nothing reads it,
and dropping it would destroy counters without preserving anything. Say if you
would rather a one-time drop ran on upgrade.

## Verification

`vole workflow run verify` passes (format, vet, build, macOS cross-build, licenses,
govulncheck, install and deployment checks, links, generated CLI reference, docs,
`go test -race`). Two test fixtures that used to rely on the hook creating schemas
now build the instance shape themselves, which is what a real instance has before
the first push.
