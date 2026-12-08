---
title: "Use the base images published from the Paca repository"
state: merged
author: keenan
base: main
head: a459872956916aabfd66e868e0323b491f9083bc
head_ref: base-images-in-paca
created: 2026-12-08T19:20:18Z
merged_base: febc86d03f8836581608bad8c75c0530f15d843b
merged_head: a459872956916aabfd66e868e0323b491f9083bc
merged_by: keenan
merged_at: 2026-12-08T20:59:42Z
---
The base images moved out of their own repository and onto the `paca` branch of the Paca repository, where their source definitions and rebuild script live. Point Vole at that store and the new Go base.

- `.vole/images/verify.yaml` and `release.yaml` now pin `paca://rodent.software/paca/images/golang:1.27.4-bookworm-amd64@sha256:fa0aafc74e89bb9effb1de459f0a1c72636b255a30d3522591643f47154ef52a`.
- `PACA_REMOTE` defaults and runner/deploy examples now name `ssh://git@…/paca.git`.
- `docs/images.md` lists the six new references and digests, points at Paca's `images/` directory, and shows the rebuild command from a Paca checkout.
- `scripts/build-base-images.sh` is removed from Vole; the pipeline moved with the definitions.
- Example references in docs and tests rename the store from `base-images` to `paca`.

The old `base-images` repository is unreferenced after this. The image contents are the same except the amd64 Go base, which was rebuilt from its Pacafile against the published Debian base; its manifest records the Pacafile and base annotations.

Depends on Paca change #101 (`01M9BHJA2VBA9FS9B8JNTR8R6S`) for the source definitions. The images themselves are already published on the Paca `paca` branch.

Verification: `vole workflow run verify` passed in a Paca VM against the new amd64 Go base.
