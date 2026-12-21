---
title: "Use a tilde favicon and remove the embedded docs theme"
state: closed
author: keenan
created: 2026-12-21T18:25:26Z
labels:
  - web
assignees:
  - keenan
---
Replace the Vole favicon with a monochrome tilde (a home-directory mark), drop the unused full-size static/logo.png asset, and remove the old local docs-theme now that it lives in the mkdocs-rodent repository. Point the docs build at the packaged Rodent theme and keep the tilde favicons under docs/assets/brand/.
