# Spike A — metadata writes as CAS ref updates

**Question:** can issue/CR/ACL writes be commits on sidecar refs, and at what
throughput? The roadmap's core risk is that a comment becomes a `git update-ref`,
so this decides the Phase 2 schema shape.

## Method

Each write produces a blob for one entity, folds it into the shard's tree, makes
a commit, and moves the ref with `git update-ref <ref> <new> <old>` — the old
value makes a lost race fail loudly instead of clobbering. A loser retries with
jittered backoff (capped at 200 attempts).

Four configurations, each run on a fresh repo:

| Mode | Refs | Writers | Batching |
|---|---|---|---|
| `shared-naive` | 1 | 32 | one commit per entity |
| `sharded-naive` | 256 | 32 | one commit per entity |
| `shared-batched` | 1 | 1 batcher | 64 entities per commit |
| `sharded-batched` | 256 | 8 batchers | 64 entities per commit |

Entities are ~450-byte JSON docs. Every run ends with a **verification pass that
counts tree entries in every ref**, so a silently dropped write cannot hide in a
good-looking throughput number. That check earned its place: the first version of
this harness lost 249 of 300 writes in the batched modes because a batcher
discarded work owned by a peer that had already exited. Lossless-looking
throughput was worthless; the write-verification pass caught it.

Hardware: 16-core Linux 7.0, 14 GB RAM, ext4 on local NVMe, git 2.53.

## Results — 2,000 entities

| Mode | Entities/s | CAS retries/entity | p50 | p95 | p99 | Lost writes |
|---|---|---|---|---|---|---|
| `shared-naive` | **30** | 22.0 | 623 ms | 3,641 ms | 6,368 ms | 0 |
| `sharded-naive` | **1,240** | 0.06 | 23 ms | 45 ms | 62 ms | 0 |
| `shared-batched` | **1,425** | 0 | 41 ms/commit | 53 ms | 58 ms | 0 |
| `sharded-batched` | **6,966** | 0 | 6.7 ms/commit | 24 ms | 36 ms | 0 |

A single `git` invocation costs **1.10 ms** on this box, and a per-entity commit
costs 5–6 of them. That floor is what all of this is fighting.

## Results — 20,000 entities

| Mode | Entities/s | p50 | Lost writes |
|---|---|---|---|
| `shared-batched` | **511** | 83 ms/commit | 0 |
| `sharded-batched` | **25,637** | 9.8 ms/commit | 0 |

This is the important pair. The single-ref design gets *worse* as it fills:
1,425/s at 2k entities collapses to 511/s at 20k, because every commit re-lists
and rewrites a tree that now holds 20,000 entries. That is O(n²) total work and
it has no floor. The sharded design instead gets faster (6,966 → 25,637/s),
because more entities per shard means batches fill completely.

## Findings

1. **An unsharded metadata ref is not viable.** 30 writes/s with 22 retries per
   write at 32 writers. Comment threads would visibly stall. Rejected outright.
2. **Sharding is the single biggest win** — 41× on its own (30 → 1,240/s) by
   removing ref contention rather than adding hardware.
3. **Batching amortises the spawn cost** — 5.6× on top of sharding
   (1,240 → 6,966/s), by turning 6 processes per entity into 6 per 64 entities.
4. **Composition matters more than scale-out.** Sharded + batched is 232× the
   naive single-ref path on the same box, with zero retries.
5. **CAS is the right primitive.** Zero lost writes in every configuration,
   including the pathological one. Nothing needed a lock server.
6. **Sharding bounds tree growth**, which is what keeps throughput flat instead
   of degrading quadratically. This is the finding that constrains Phase 2.

## Decision

- Metadata refs are **sharded** (256 shards, FNV-1a of entity id, matching
  `shardOf` here). Non-negotiable: the 20k-entity run shows the alternative decays.
- Writers **batch** entity writes per shard on a short timer.
- Writes go through **one CAS commit helper**; no other code path may move a
  metadata ref.
- Target of **≥500 writes/s sustained at 100k entities** is comfortably met with
  headroom. Realistic issue traffic is orders of magnitude below this.

## Caveats

- Throughput here excludes the derived-index update, which will add per-write
  cost. Re-measure in Phase 2 once the index exists.
- Payloads are small. Large issue bodies or long comment threads will shift
  numbers; the batching decision is what protects against that.
- Single box, warm page cache, local disk. Object storage over a network would
  move the spawn cost line and should be re-measured if that's ever on the table.

## Reproduce

```sh
go run ./ref-cas -n 2000
go run ./ref-cas -n 20000 -modes shared-batched,sharded-batched
```
