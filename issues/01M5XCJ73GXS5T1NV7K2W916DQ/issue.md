---
title: "P2: Add supply-chain, fuzzing, load, and observability hardening"
state: open
author: keenan
created: 2026-10-27T00:36:02Z
labels:
  - p2
  - security
  - supply-chain
  - testing
  - tracking
assignees:
  - keenan
---
## Why

These are post-launch hardening items that improve assurance but are not required to close P0/P1.

## Scope

- [ ] SBOM generation, checksums, and signed release artifacts (cosign/minisign).
- [ ] Dependency-review and license checks in CI.
- [ ] Fuzz targets for `ssh.splitCommand`, Git HTTP routing, LFS pkt-line parsing, path validators, metadata parsers, workflow/image YAML, and markdown sanitization.
- [ ] Load tests for concurrent clones, blob/raw/page reads, code search, auth begin/finish, and artifact downloads.
- [ ] Structured security event logging and alerts: failed auth, ACL changes, audit write failures, disk usage, runner auth failures, certificate expiry.
- [ ] External review focused on CI runner isolation and the WebAuthn/session flow.
- [ ] Restore-from-backup drill and documented incident response.

## Acceptance

- Release artifacts are verifiable.
- Fuzzers run clean for a defined budget.
- Alerts fire on the security events above.
