---
title: "ci: use the flat Pacafile bootstrap schema"
state: open
author: keenan
base: main
head: 1e8b3c5b6e9085803c76eccded49c848a9edf370
head_ref: quality/bootstrap-ux
created: 2026-12-26T17:08:03Z
---
Follow Paca's v1alpha3 Pacafile refactor:

- Update shared `.vole/images` recipes to the flat bootstrap form and `resources.disk`.
- Allow `resources.disk` in image-file definitions while keeping CPU and memory controlled by the runner.
- Include resources in the structural image build digest so disk-size changes rebuild the prepared image.
- Bump the Paca module dependency to the new schema and update tests and docs.
