---
title: "A runner never prunes images, so its image store grows without bound"
state: closed
author: keenan
created: 2026-11-26T20:16:13Z
labels:
  - availability
  - ci
assignees:
  - keenan
---
## Why

Three of the four things a runner puts on disk are bounded by Vole. The fourth
is not.

- The job cache is capped by `--cache-size` and trimmed at startup and on a
  timer (`ci/agent/agent.go:392`, `ci/agent/agent.go:1287`).
- The saved checkouts are capped by `--git-cache-size` and maintained before
  work starts (`ci/agent/agent.go:374`).
- A job's own tree is removed when the job ends, and `--disk-reserve` stops a
  job that would cross the reserve (`ci/agent/disk.go`).
- Image storage is nobody's: `docs/runner.md` says the OCI runtime owns it,
  and nothing under `ci/` ever calls `image prune` or `image rm`.

It grows two ways:

- An `image-file:` definition is tagged by digest (`ImageTag`,
  `ci/container/container.go:434`), and `ci/agent/build.go:95` reuses that tag
  when it is present. So every edit to `.vole/images/` leaves a permanent new
  tag, and the old one stays after no workflow refers to it any more.
- `--container-pull always` re-pulls a moved registry tag, and the layers the
  previous image held are left dangling.

`--disk-reserve` is the wrong tool here. It stats the filesystem holding
`--dir` once a second (`ci/agent/agent.go:1822`) and stops the job, so a runner
whose image store has filled is out of service for every repository it serves,
and the bytes it needs back are exactly the ones it refuses to reclaim. The
reserve is the right bound for writes a job makes; it cannot touch what the
runtime accumulated.

## Scope

- [ ] Add a runner flag beside the other two caps (`cmd/vole/runner.go:38`),
      threaded through `agent.Options` the way `CacheMaxBytes` and
      `GitCacheMaxBytes` are. Decide its shape before writing it: a size cap
      (consistent with the other two), an age policy (what the runtimes' own
      prune filters express best), or "prune when `freeBytes` is below
      `--disk-reserve`" (the actual symptom).
- [ ] Never remove an image a live job is using. Job containers already carry
      labels, so a container that references an image is discoverable; a prune
      that races the lease has to lose.
- [ ] Never remove the tag of the job being leased either, and tolerate the
      runtime failing to prune an image that a running container holds in a
      way the query cannot see.
- [ ] Runtime-aware, and conservative by default: `docker image prune -a
      --filter until=…`, `podman image prune -a --filter until=…`, nerdctl
      equivalent. An unfamiliar runtime or an unrecognised error means no
      pruning and one line saying why, not a runner that refuses to serve.
- [ ] Run it on the cache trimmer's beat (`cacheTrimInterval`) and at startup
      next to `maintainTrustedCaches`, so a host that filled up while nobody
      was watching reclaims before it fails a job rather than after.
- [ ] Say how much was reclaimed, in the form `jobcache.Trim` already uses
      (`vole runner: trimmed 1.2 GB from the job cache`).
- [ ] Decide what happens to `vole/image-file:*` tags. Expiring them costs a
      rebuild, and the rebuild needs the runtime's network to fetch base images
      — which a `--container-pull never` or offline runner does not have, so an
      eviction there turns a warm cache into a job that cannot start. Options
      are: dangling layers only (safe, does not bound digest churn), age-based
      expiry of built tags, or keep the newest N tags per image name. This is
      the part worth arguing about before the flag is named.
- [ ] Document it: the Images row in `docs/runner.md` (What a job may
      consume), the sizing paragraph in `docs/deploy/runner.md`, and
      regenerate `docs/cli.md` with `vole help --markdown`.

## Acceptance

- A runner with an image budget configured, and an image store grown past it,
  reclaims space at startup and on the trimmer's beat, and reports the amount.
- No job fails because of pruning: what is in use is skipped, and an error is
  said once and then forgotten.
- A runner whose runtime cannot prune keeps serving, with one line of
  explanation at startup rather than a repeated failure.
- `--container-pull never` and an offline runner keep every image they still
  need, or the flag is refused for them with a reason.
- `vole help runner`, `docs/cli.md`, and the two reference pages agree with the
  behavior.

## Open questions

- Default on or off? On bounds the disk nobody else bounds; off keeps a
  verified-by-digest local image set that CI can rebuild from without network.
- Is a size cap the right unit when the runtime reports sizes unevenly, or does
  an age policy express the intent better?
- Does this belong in `ci/container` (where `Exists` and `Build` live) as a
  runtime capability, or in `ci/agent` beside the two existing trimmers? The
  answer decides whether `ci/container` grows a prune that `vole workflow run`
  can use too, which builds images locally on a developer's machine.
