---
title: "Use the GitHub Homebrew tap name in install docs"
state: open
author: keenan
base: main
head: 4e61827562ebe7c36ff3b6a873f735f45b2aa8f6
head_ref: docs/homebrew-github-tap
closes:
  - 01MAFGAWEP9HJ8D890Y76CEWWJ
created: 2026-12-22T18:31:22Z
---
The Vole Homebrew tap now lives at https://github.com/rodent-software/homebrew-vole, so it can be added with `brew tap rodent-software/vole`. The formula still downloads release binaries from https://rodent.software. This updates the two install docs that still showed the old explicit forge URL.

Checks run: `vole workflow check`, `python3 scripts/check-links.py`, and `git diff --check`. Full `vole workflow run verify` not run for this docs-only change.
