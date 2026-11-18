---
title: "Make a job checkout follow the remote it was told to use"
state: merged
author: keenan
base: main
head: 5baf4e736be8096457f877f5e8b18f73404ed5c5
head_ref: runner-follows-remote
closes:
  - 01M7NX0Z157FATSW9DPSXWBYPF
created: 2026-11-17T23:21:32Z
merged_base: 8a4af42e3ce2baa444d46b048c55c6dd90298ca7
merged_head: 5baf4e736be8096457f877f5e8b18f73404ed5c5
merged_by: keenan
merged_at: 2026-11-18T04:17:01Z
---
## Why

Cutting the forge over to the front door took CI down: every job failed at checkout with `ssh: connect to host rodent.software port 2222: Connection refused`, while the runner was already configured for the portless remote. #316 has the incident. This is the fix for both causes.

## `prepareWorktree` follows the configured remote

The cache is cloned once and afterwards only fetched. Its `origin` was therefore frozen at the URL from the day the cache was created, and a change of `--remote` — a port, a host, or the front door replacing Vole's own listener — left it fetching an address that no longer exists.

It now runs `git remote set-url origin <url built from --remote>` before the fetch, on the cached path. The cache follows the runner's configuration; nothing has to be repaired by hand.

## `RepoURL` keeps the SSH user

`ssh://git@host` became `ssh://host/repo.git`. Vole's own listener ignores the requested name, so this was invisible for as long as direct mode was the only mode. sshd uses that name to pick the operating-system account, so a checkout without it asks for `ci-runner@host`, which cannot exist.

The user is copied as the name only. A password in the URL has no meaning over SSH and must not be reproduced in a URL this builds.

## Tests

- `TestPrepareWorktreeFollowsAChangedRemote` extends the existing worktree fixture: a third `prepareWorktree` with a different base URL asserts the cache's `origin` moved to it.
- `TestRepoURLKeepsTheSSHUser` covers user/no-user and port/no-port, plus a base URL that already names a repository.

Neither existed: the worktree test always used one remote, and `RepoURL` had no test at all.

## Verification

- `gofmt -l .`, `go vet ./...`, `go build ./...` clean.
- `go test -tags sqlite_fts5 -race ./...` pass.
- The live runner's cache was repaired by hand to restore CI during the cutover; this change is what makes that repair unnecessary and makes an evicted cache safe again. The next `--cache-size` eviction was the silent failure waiting to happen.

Closes #316.
