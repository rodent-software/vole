---
title: "Default runner image pulls to the --remote instance's Paca store"
state: open
author: keenan
base: main
head: c9ed4ae889845f758559ad4b6476b2e84ca1050a
head_ref: fix-runner-paca-remote
closes:
  - 01MAHTW50FDTFCR21A9M9GP148
created: 2026-12-23T16:14:06Z
---
A runner failed to pull the hosted Go base image with "no Git LFS remote configured". The runner's --remote already identifies the instance, but Vole passed only the logical paca:// reference to Paca, which needs PACA_REMOTE or remotes.json to resolve it. Installer templates set PACA_REMOTE; hand-configured runners and Windows service installs do not.

The Paca executor now receives --remote and, when Paca has no remote configuration (no PACA_REMOTE and no remotes.json), passes a direct locator for references into that instance's paca repository. Explicit Paca configuration still takes precedence, and other hosts or repositories are left to Paca's configured remotes. Tests cover the fallback, explicit PACA_REMOTE, remotes.json, and runner wiring; docs and packaging comments describe the default.
