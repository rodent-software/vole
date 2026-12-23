---
title: "Derive Paca remote from runner --remote for instance images"
state: closed
author: keenan
created: 2026-12-23T16:13:44Z
labels:
  - bug
  - ci
assignees:
  - keenan
---
A runner failed to pull paca://rodent.software/paca/images/golang:1.27.4-bookworm-amd64@sha256:... with "no Git LFS remote configured". Runners configured outside runner-install.sh or the cloud-init template, including Windows service installs, can lack PACA_REMOTE, and the failure only appears on the first remote image pull.

Make the Paca executor accept the runner's --remote and, when Paca has no remote configured (no PACA_REMOTE and no remotes.json), pass a self-contained locator for paca:// references into that instance's paca repository. Explicit Paca configuration still wins. Update the runner, image, packaging, and Windows docs, with tests for the fallback and explicit-config precedence.
