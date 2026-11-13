---
title: "Restructure documentation around reader tasks"
state: merged
author: keenan
base: main
head: 34a6094aa42dfc5760bf3b3d737887b7b093082e
head_ref: docs/front-door-rewrite
closes:
  - 01M7B6X6RDYBAP3JVA5SYSA1K8
created: 2026-11-13T20:37:11Z
merged_base: b7383c19b91e9879dd4f20f9ccfb96e4381cebbd
merged_head: 34a6094aa42dfc5760bf3b3d737887b7b093082e
merged_by: keenan
merged_at: 2026-11-13T21:30:12Z
---
Rebuild the documentation around reader goals and executable paths.

Highlights:
- A shorter overview, install, and quickstart path.
- Task-oriented issue, review, workflow, deployment, access, and operations guides.
- Dedicated references for issue files, change-request semantics, configuration, customization, and access control.
- Reader-goal navigation in MkDocs.
- Corrected stale or unworkable examples, including main-branch setup, remote enrollment prerequisites, and PostgreSQL readiness under an unprivileged uid.

Verification:
- Full vole workflow run verify passed twice.
- Quickstart and issue/change/review/merge flow passed in a throwaway instance.
- PostgreSQL service workflow passed locally.
- doccheck passed with zero errors and warnings across all pages.
- mkdocs build --strict and Markdown/deployment link checks passed.
- Rendered overview, quickstart, and deep-link target inspected in Firefox.
- docs/cli.md is unchanged and matches the generator.
