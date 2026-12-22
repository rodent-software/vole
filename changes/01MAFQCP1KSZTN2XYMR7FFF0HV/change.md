---
title: "Add runner-install.sh bootstrap and document prebuilt guest assets"
state: open
author: keenan
base: main
head: 0df7a00444ed4c87c6e31f81857db88a040bd90d
head_ref: runner-install
closes:
  - 01MAFQ3Y9R1MS1FZVQ2ND6RGNE
created: 2026-12-22T20:34:22Z
---
Publishes packaging/runner-install.sh in releases and on the stable channel. It installs Vole/Paca, installs guest assets with paca assets install-linux, configures the Linux ci-runner/systemd service or macOS LaunchAgent, pins the host key, supports dry-run/check, and prints registration commands. Updates runner and deployment docs and cloud-init references. Verified with go test ./..., check-install.sh, check-runner-install.sh, check-deploy.py, check-links.py, workflow check, and Linux/macOS dry-runs.
