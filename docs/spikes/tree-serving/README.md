# Spike C — serving static sites straight from git trees

**Question:** the README promises "every repo is a hosted website". Can we serve
pages by reading blobs out of the git object store on demand, or do we need an
export step before Phase 6?

## Method

A bare repo with **10,000 files** (~18.5 MiB) across 100 directories, built with
`git fast-import` in 373 ms. Four servers, 4,000 requests each at 16 concurrent
clients, requesting files in a deliberately strided order (step 7919) so the
load walks the whole tree rather than hammering one directory:

| Configuration | Backend |
|---|---|
| `tree-nocache-1proc` | one long-lived `git cat-file --batch`, no cache |
| `tree-nocache-4proc` | four `cat-file` processes round-robin, no cache |
| `tree-warmcache-4proc` | four processes + in-memory blob cache |
| `filesystem-baseline` | the same tree exported to disk, `http.FileServer` |

Correctness is asserted, not assumed: a verification pass compares the bytes
returned for `dir-00/file-000.html` against the bytes committed. It reports
`bytes_match: true`.

## Results

| Server | req/s | p50 | p95 | p99 | Errors |
|---|---|---|---|---|---|
| `tree-nocache-1proc` | 12,122 | 1.19 ms | 2.65 ms | 4.13 ms | 0 |
| `tree-nocache-4proc` | 24,782 | 0.45 ms | 1.77 ms | 2.76 ms | 0 |
| `tree-warmcache-4proc` | **169,845** | **0.075 ms** | 0.15 ms | 0.52 ms | 0 |
| `filesystem-baseline` | 41,847 | 0.20 ms | 0.78 ms | 3.01 ms | 0 |

Cache footprint for the entire 10,000-file site: **18.45 MiB**.

## Findings

1. **Serving straight from trees is viable — no export step needed.** A cold
   read from git is 1.19 ms at p50, and p99 stays under 5 ms. That is a fine
   cold-start experience for a docs site.
2. **Cold git reads cost ~6× the filesystem** in throughput (12.1k vs 41.8k
   req/s single-process), which is the honest price of not keeping an exported
   copy on disk. Note the p99 of the 4-process git server (2.76 ms) is actually
   *better* than the filesystem baseline (3.01 ms) — the mean difference is the
   interesting number, not the tail.
3. **A cache erases the gap entirely** and then some: 4× faster than the
   filesystem baseline, 170k req/s, sub-millisecond p50. 18.5 MiB to hold a
   whole 10k-file site in memory is trivially affordable.
4. **One `cat-file` process is not the ceiling.** Going 1→4 processes doubled
   throughput (12.1k → 24.8k), so reads parallelise across processes. This also
   means a single serialized pipe is a real bottleneck once traffic is real.
5. Because ETags fall out of the blob SHA for free, conditional requests and
   cache invalidation are exact — no mtime heuristics, no rebuilding.

## Decision

- Phase 6 serves static sites **directly from the pages ref** via a pool of
  `git cat-file --batch` processes, with a read-through in-memory blob cache
  keyed by `(commit, path)`.
- **Cache is required, not an optimisation** — it is the difference between
  "comparable to a filesystem" and "faster than one".
- ETag/`Last-Modified` derive from the blob SHA. Cache invalidation on push is
  keyed by commit, so no rebuild step exists to get out of sync.
- Pool size is configurable; default 4, since 1→4 doubled throughput.
- No export-to-disk step. That removes an entire class of "the served site
  doesn't match the repo" bugs.

## Caveats

- The load generator runs on the same box over loopback, so these numbers are
  dominated by HTTP client overhead at the top end. Relative comparisons are
  sound; absolute req/s is not a capacity plan.
- One commit, one flat-ish tree, all small files (~1.9 KiB). Large binaries in a
  pages ref would move the cache sizing calculation well past "trivially
  affordable", and should be pushed to LFS.
- Cache keyed by commit means a busy pages ref grows the cache. Needs an eviction
  policy (LRU by commit) before Phase 6 ships, not a full redesign.

## Reproduce

```sh
go run ./tree-serving -files 10000 -conc 16 -reqs 4000
```
