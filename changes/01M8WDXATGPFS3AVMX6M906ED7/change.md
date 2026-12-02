---
title: "Replace the runner allowlist with a runner role"
state: open
author: keenan
base: main
head: cc5123a549d8d0991e74a88fff8208b5071d1192
head_ref: 282-runner-role
closes:
  - 01M7BGTHANS7FGF065CJSP55SF
created: 2026-12-02T22:27:26Z
---
Adds a `runner` role between `contributor` and `maintainer`, replacing the
per-repository runner allowlist.

The role may lease and run jobs, report checks that count, publish the
instance's `pages_ref`, upload artifacts, and attach release pointers. It is
above `reader` and `contributor`, so it can clone and use its own contributor
branch, but below `maintainer`, so it cannot push shared branches, triage, or
approve. Maintainers and admins are implicitly runners.

Existing `runners` allowlist entries are folded into the role on read and the
retired field is no longer written. The `acl runners` commands and the Settings
runner checkbox are removed; `acl set-role <repo> <account> runner` replaces
them.

Canonical role names are now nouns: `none`, `reader`, `contributor`, `runner`,
`maintainer`, `admin`. The old spellings `read`, `contribute`, and `maintain`
remain accepted aliases and normalize on the next write.

Closes #282.

Tests cover a read account being refused when it publishes the site, a runner
publishing the configured site ref, artifact uploads, release pointers, and the
full workflow deploy path with a runner-role bot. `go test ./...` and
`vole workflow run verify` pass.
