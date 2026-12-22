---
title: "Map forge importers in a design spike"
state: open
author: keenan
base: main
head: 817624501b534a7979d6c352e2049ed35b2f0d15
head_ref: import-spike
closes:
  - 01MADEMHC4CN210Y0R71R503QW
created: 2026-12-21T23:23:50Z
---
# Forge importer mapping spike

See `IMPORTERS.md` for the full mapping analysis.

This spike covers how GitHub, GitLab, and Forgejo/Gitea (with Bitbucket Cloud later) map onto Vole's Git, LFS, issue, change-request, review, release, and workflow models, including:

- Git history, branches, tags, and LFS mapping directly; approvals and CI/ACL/secret history do not.
- Identity policy: explicit mappings for real accounts plus a dedicated import bot fallback, never synthesized accounts or bio-based provenance.
- Proposed per-item provenance as a single optional `import` map in frontmatter.
- Hard metadata limits and transform policies.
- New, empty repositories only: importers refuse a target with existing refs or metadata, do not merge into existing work, and recover from partial failure by deleting and retrying.

The spike is design-only; no importer code is included.
