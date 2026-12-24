---
title: "Use direct Git+LFS locators in repository image definitions"
state: closed
author: keenan
created: 2026-12-23T16:57:11Z
assignees:
  - keenan
---
Switch .vole/images/verify.yaml and .vole/images/release.yaml from logical paca:// references to self-contained ssh://git@rodent.software/paca.git/images/... locators. Runners are now on v0.3.1, which accepts direct locators, so the repository's CI no longer needs a Paca remote mapping.
