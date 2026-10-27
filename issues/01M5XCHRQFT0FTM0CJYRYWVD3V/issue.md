---
title: "Production security hardening tracking issue"
state: open
author: keenan
created: 2026-10-27T00:35:48Z
labels:
  - p0
  - production
  - security
  - tracking
assignees:
  - keenan
---
Tracking issue for the production security hardening plan.

**Goal:** make Vole safe to expose as a production forge. Close all P0 and P1 items before public deployment; P2 can follow after launch.

**Threat model**

- Trusted: host OS, instance admins, runner operators, `git`, the OCI runtime.
- Untrusted: anonymous web clients, repository content, contributors, workflows, site content, LFS/artifact bytes, invite links, and CI job containers.
- Semi-trusted: maintainers, who can write metadata and approve changes.
- Highest-risk boundary: a CI runner executes arbitrary repository code.

**P0 — before any public deployment**

- [ ] Go toolchain update and vulnerability scanning
- [ ] Bound and stream untrusted read-path objects
- [ ] Git HTTP and HTTP server limits
- [ ] SSH availability and host-key handling
- [ ] Audit log trust
- [ ] Configuration validation and `dev_login` guard
- [ ] Deployment file modes and systemd hardening

**P1 — before production traffic, or in the first maintenance window**

- [ ] Auth, session, and invite-token hardening
- [ ] ACL races and approval/runner authorization durability
- [ ] CI runner trust boundary
- [ ] Web transport, URL generation, and CSP
- [ ] Quotas and abuse controls

**P2 — post-launch**

- [ ] Supply chain, fuzzing, load testing, and observability

**Definition of done**

- `govulncheck ./...` clean on the release toolchain.
- `go test -race ./...` and `go vet ./...` clean.
- Every security fix has a regression test that failed before the fix.
- Staging soak and load tests show bounded memory, file descriptors, and process counts.
- Deployment runbook covers TLS, firewall, backups, audit shipping, and incident response.

This issue will be updated with links to the child issues as they are filed.
