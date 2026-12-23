---
title: "Document the published Vole container image"
state: merged
author: keenan
base: main
head: 489b2263a88c3ef2704406dcb91e16fff727b941
head_ref: document-container-image
closes:
  - 01MAGGHTTQYNF720T8J8HWE09K
created: 2026-12-23T03:55:37Z
merged_base: 1ab5d9c32b1c211a9cdf1e33dc2e0f1da64b21b2
merged_head: d3625ee893aeab7b853e56d6253acecbde875f22
merged_by: keenan
merged_at: 2026-12-23T16:23:56Z
---
Adds a Deploy in Docker page covering the GHCR image, release tags and platforms, volume and port setup, account and repository creation, custom configuration, backups, and the server-only scope. Links it from Install, the overview, the quickstart, the LLM index, the README, deploy/README.md, and the MkDocs navigation.

Verified locally: python3 scripts/check-links.py, python3 scripts/check-deploy.py, vole workflow check, mkdocs build --strict, and git diff --check. The branch verify workflow runs in CI.
