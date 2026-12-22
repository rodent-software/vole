---
title: "Add admin repo edit for repository settings"
state: merged
author: keenan
base: main
head: 74db80c8f40299238abb2bfc1c96b8197b6a0861
head_ref: repo-settings-cli
closes:
  - 01MADJDPEV8A2JBFJAMXCBGSSB
created: 2026-12-22T00:33:03Z
merged_base: 38e3bce399f8612792d1be8c220f7ac573e913e2
merged_head: 74db80c8f40299238abb2bfc1c96b8197b6a0861
merged_by: keenan
merged_at: 2026-12-22T00:51:44Z
---
The web settings page can change a repository's description, default branch, and visibility, but the local CLI and SSH admin API had no equivalent commands. Importers need default-branch and visibility updates, and the admin CLI is expected to be at parity with the web UI.

Add `vole admin repo edit <name> [--description <text>] [--default-branch <branch>] [--visibility private|public]`, available locally and through `vole admin --remote`.

- A partial update: omitted fields stay unchanged; an explicit empty `--description` clears it; at least one field is required.
- Shares validation with the web settings page: one-line description capped at 500 characters; private/public visibility; default branch must exist and must not be the metadata, contributor, or artifacts branch.
- Stores shared repo helpers and an instance `EditRepo` that updates the derived index and refreshes the default-branch head summary.
- Keeps web settings on the same validation and visibility helper.
- Regenerates `docs/cli.md` and documents the command in `docs/accounts-and-access.md`.

Verification: `go vet ./...`, `CGO_ENABLED=0 go test ./...`, `CGO_ENABLED=1 go test -race -count=1 ./...`, `vole workflow check`, and `python3 scripts/check-links.py`.
