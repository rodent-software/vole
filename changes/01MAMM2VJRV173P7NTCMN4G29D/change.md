---
title: "Use Paca v0.5.0 self-contained image definitions"
state: merged
author: keenan
base: main
head: 4c5d2b1e8bc02e74d8a70e461f79ab8071821dba
head_ref: feat/paca-v0.5
created: 2026-12-24T18:12:47Z
merged_base: 17853f10cbf56706b666bd8131952eb171705f4f
merged_head: 4c5d2b1e8bc02e74d8a70e461f79ab8071821dba
merged_by: keenan
merged_at: 2026-12-24T18:28:15Z
---
Follow-up to #621 after Paca v0.5.0 was released.

- Bump `rodent.software/paca` from v0.4.0 to v0.5.0.
- Match Vole's image validation to the new PacaFile model: every PacaFile is a complete image definition built from bootstrap media; a local image name in `from` is rejected by Paca, and `from` is optional (only `scratch` is accepted for older recipes).
- Accept catalog `bootstrap: <name>` shorthand (Paca supplies the platform) and bootstrap-only definitions with no build steps.
- Remove the now-meaningless `ImageDef.From` field and update the image reference documentation and tests.

Existing repository `.vole/images` recipes stay in the explicit form until the forge itself is updated, because the current v0.4.0 forge validates tag workflows with Paca v0.4.0. They remain valid under v0.5.0.
