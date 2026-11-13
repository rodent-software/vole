---
title: "P2: Restructure the documentation around reader tasks"
state: closed
author: keenan
created: 2026-11-13T19:42:15Z
labels:
  - p2
assignees:
  - keenan
---
The documentation site mixes tutorials, how-to guides, and exhaustive reference material. The primary reading path is dense, and several pages repeat details owned by another page.

Restructure the MkDocs navigation and rewrite the user-facing guides around the jobs readers need to do: get started, collaborate, run CI, publish work, and administer an instance. Keep detailed schemas and generated command help in reference pages, preserve important behavior and security boundaries, and verify every changed link and documented command.

Acceptance criteria:
- The introduction, install, and quickstart form a short path to a first success.
- Guides lead with prerequisites, executable steps, and a clear next step.
- Detailed reference material does not interrupt task-oriented procedures.
- The navigation groups pages by reader goals and reaches every documentation page.
- Relative links and fragments pass scripts/check-links.py, and mkdocs build --strict succeeds.
- docs/cli.md remains generated and unchanged.
