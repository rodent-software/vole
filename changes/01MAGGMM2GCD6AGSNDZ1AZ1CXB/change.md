---
title: "Document the published Vole container image"
state: open
author: keenan
base: main
head: 489b2263a88c3ef2704406dcb91e16fff727b941
head_ref: document-container-image
closes:
  - 01MAGGHTTQYNF720T8J8HWE09K
created: 2026-12-23T03:55:37Z
---
Adds a Deploy in Docker page covering the GHCR image, release tags and platforms, volume and port setup, account and repository creation, custom configuration, backups, and the server-only scope. Links it from Install, the overview, the quickstart, the LLM index, the README, deploy/README.md, and the MkDocs navigation.

Verified locally: python3 scripts/check-links.py, python3 scripts/check-deploy.py, vole workflow check, mkdocs build --strict, and git diff --check. The branch verify workflow runs in CI.
