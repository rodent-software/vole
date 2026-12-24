---
title: "Spike: forge importer mapping for GitHub, GitLab, and Forgejo"
state: closed
author: keenan
created: 2026-12-21T23:22:54Z
assignees:
  - keenan
---
Spike to map popular forge models (GitHub, GitLab, Forgejo/Gitea, and Bitbucket Cloud) onto Vole's Git, LFS, issue, change-request, review, release, and workflow models. The goal is to identify what migrates directly, what needs transformation, and which invariants Vole cannot represent before choosing the first providers and writing import code.

Deliverable: a design note with per-provider mappings, decisions needed, and a phased scope.
