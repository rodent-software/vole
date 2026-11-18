---
title: "P1: A job checkout drops the SSH user, and a cached checkout keeps the old remote"
state: closed
author: keenan
created: 2026-11-17T23:21:11Z
labels:
  - bug
  - ci
  - deployment
  - p1
---
Cutting the forge over to the front door took CI down for ~20 minutes, for two reasons that are both invisible until `--remote` changes or a cache is evicted.

## Symptom

Every job failed at checkout, three attempts in a row:

```
vole runner: cannot prepare a checkout of vole at 8a4af42e: git fetch: exit status 128: ssh: connect to host rodent.software port 2222: Connection refused
```

The runner was already told `--remote ssh://git@rodent.software`.

## Cause 1: a cached checkout keeps the clone remote it was born with

`prepareWorktree` clones once into the cache and afterwards only runs `git fetch origin` in it. The origin URL comes from the `--remote` the runner had *that day*; changing `--remote` — a new port, a new host, or the front door replacing Vole's own listener — leaves the cache fetching from an address that no longer exists. Nothing reconciles it, so every job fails until somebody edits the checkout by hand.

```
$ git -C /var/lib/vole-runner/vole remote -v
origin  ssh://rodent.software:2222/vole.git (fetch)
```

## Cause 2: `client.RepoURL` drops the SSH user

`RepoURL("ssh://git@host", repo)` returned `ssh://host/repo.git`. That was harmless while Vole's own listener authenticated the key and ignored the name the client asked for. sshd does not: the name selects the operating-system account, so a checkout with no user asks for `ci-runner@host`, which does not exist.

The cache was hand-corrected to `ssh://git@rodent.software/vole.git` to restore CI, which hides the second defect. It comes back the moment the cache is evicted by `--cache-size`, or a fresh runner starts: the fresh clone would be built without `git@` and fail.

## Why no test caught it

The worktree test passes `ssh://git@example.invalid` and a fake `ssh` that ignores its arguments, so the URL's shape never mattered; and nothing exercised a *second* `prepareWorktree` with a different remote. `RepoURL` had no test at all.

## What to fix

- `RepoURL` keeps the URL's user (the name only, never a password).
- `prepareWorktree` sets `origin` to the URL built from the current `--remote` before fetching into an existing cache, so the cache follows the argument rather than the day it was created.
- Tests: `RepoURL` with and without a user and with and without a port; a cached `prepareWorktree` with a changed remote, asserting the origin moved.

## Acceptance criteria

- A runner told a new `--remote` uses it on its next job without touching the cache by hand.
- A job checkout's remote carries the same user as `--remote`.
- A cache evicted and re-cloned lands on the same URL as one that was already there.
