---
author: keenan
created: 2026-11-06T22:01:19Z
reply_to: ""
---
Decision recorded: `/cache` stays the runner's cache. Concurrent builds of the same
repository share a namespace, and the tool caches' own locking is what makes that
safe; the runner's job is the lifetime, not the contents.

I also corrected item 3 of the body. `--no-cache` was already scoped to the job's
own namespace — my earlier claim that it deletes a sibling's cache was wrong. What
it is missing is the lock: the removal after a job, and `Clear` at startup, can land
on a namespace another job or another process has mounted.

That is slice 1, up as #217 (`runner-cache-locks`):

- `ci/cache`: `Lock` / `LockExclusive` / `TryLockExclusive` via `flock` on unix and
  a process-local `RWMutex` elsewhere, following `core/git`.
- `Trim` and `Clear` take the exclusive lock without waiting and skip a namespace
  that is held, so a mounted tree is never deleted under a build.
- A job holds its namespace from before the container starts until after it stops;
  `--no-cache` holds it exclusively and empties it under that hold.
- The runner trims at startup and then on a five-minute timer instead of after each
  job, so eviction is no longer tied to one job's lifetime.
- `vole workflow run` gets the same lock.
- Lock files live under `<root>/.locks`, mirroring the namespace, and are never
  deleted — the `gitcache` rule.

`vole workflow run verify` passes on the branch (format, vet, build, licenses,
govulncheck, packages, deployment files, links, `go test -race ./...`).

Remaining for slice 2: `--jobs`, the `s.stream` refactor, per-process startup work
and one-fatal-error-cancels-all, then the image-build singleflight and the docs.
