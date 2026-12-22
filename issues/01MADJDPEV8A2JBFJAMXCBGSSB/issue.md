---
title: "Add admin repo settings commands for description, visibility, and default branch"
state: closed
author: keenan
created: 2026-12-22T00:29:04Z
assignees:
  - keenan
---
The web settings page can edit a repository's description, default branch, and visibility, but the local CLI and SSH admin API have no equivalent commands. Importers need at least default-branch and visibility updates after creating a repository, and the CLI is meant to be at parity with the web UI.

Add an `admin repo edit <name>` subcommand available locally and over `vole admin --remote`, accepting `--description <text>`, `--default-branch <branch>`, and `--visibility private|public`. Omitted fields stay unchanged; an explicitly empty description clears it; at least one field is required.

Acceptance criteria:
- Same validation as the web settings page: one-line description capped at 500 characters; default branch must exist and must not be the internal metadata branch, a contributor branch, or the artifacts branch; visibility private/public only.
- Updates the derived index and refreshes the default-branch head summary.
- Works through both `vole admin repo edit` and `vole admin --remote ... repo edit`.
- Regenerate `docs/cli.md` and add tests for validation, partial updates, clearing the description, local CLI, SSH admin, and web settings using the shared validation.
