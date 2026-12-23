---
title: "Use direct Git+LFS image locators without a Paca remote"
state: merged
author: keenan
base: main
head: 1ab5d9c32b1c211a9cdf1e33dc2e0f1da64b21b2
head_ref: fix-runner-paca-remote
closes:
  - 01MAHTW50FDTFCR21A9M9GP148
created: 2026-12-23T16:14:06Z
merged_base: 756ea55eb46c667ee06664afd18e0a6e00f050cb
merged_head: 1ab5d9c32b1c211a9cdf1e33dc2e0f1da64b21b2
merged_by: keenan
merged_at: 2026-12-23T16:23:51Z
---
A runner failed to pull the hosted Go base image with "no Git LFS remote configured". Logical paca:// references need Paca to map a prefix to a Git remote, but the runner's --remote already identifies the instance.

Vole now accepts self-contained Git+LFS image locators in workflow image: fields and Pacafile from: bases, such as ssh://git@host/repo.git/images/name:tag. The locator carries the repository endpoint, so Paca pulls it without PACA_REMOTE or remotes.json. The executor also keeps the fallback that derives a direct locator for logical paca:// references into the --remote instance's paca repository when Paca has no remote configured. Paca's current Pacafile parser only accepts logical bases, so Vole masks a direct from value for validation and restores the original text.

The Images tab now displays and copies direct locators, docs and CLI help use direct locators for examples, and paca:// remains supported. Runner install templates keep writing PACA_REMOTE for existing paca:// workflows and older pinned binaries, but direct locators need no remote. Tests cover direct locators across parsing, Pacafile validation, Paca pulls, runner wiring, and the Images page.
