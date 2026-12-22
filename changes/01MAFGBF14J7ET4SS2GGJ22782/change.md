---
title: "Use the GitHub Homebrew tap name in install docs"
state: merged
author: keenan
base: main
head: 6ad9797f6397336e14e965f7bcee00b66d13da39
head_ref: docs/homebrew-github-tap
closes:
  - 01MAFGAWEP9HJ8D890Y76CEWWJ
created: 2026-12-22T18:31:22Z
merged_base: 74db80c8f40299238abb2bfc1c96b8197b6a0861
merged_head: 6ad9797f6397336e14e965f7bcee00b66d13da39
merged_by: keenan
merged_at: 2026-12-22T18:43:05Z
---
The Vole Homebrew tap now lives at https://github.com/rodent-software/homebrew-vole, so it can be added with `brew tap rodent-software/vole`. The formula still downloads release binaries from https://rodent.software. This updates the two install docs that still showed the old explicit forge URL.

Checks run: `vole workflow check`, `python3 scripts/check-links.py`, and `git diff --check`. Full `vole workflow run verify` not run for this docs-only change.
