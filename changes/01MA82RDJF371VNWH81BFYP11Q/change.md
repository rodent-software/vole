---
title: "Unify badges and finish the material token ladder"
state: merged
author: keenan
base: main
head: 903b488d61b3a8b2f467af418eaf53241fa2d4a0
head_ref: refine-state-badges
closes:
  - 01MA82PBPASQ41AZ5S4QN96NCJ
  - 01MA83HPTPDJDZ6VBD1A3S5H53
created: 2026-12-19T21:19:06Z
merged_base: 5fe12877378e54de97ec818f51c1c9e7db079630
merged_head: 903b488d61b3a8b2f467af418eaf53241fa2d4a0
merged_by: keenan
merged_at: 2026-12-19T21:53:46Z
---
The forged workbench pass left a fading lamp glow on state badges and run status labels, related badges with separate scales, and a handful of one-off material values.

Remove the glow and the redundant indicator dot from .state badges, then give labels, state plates, and filter chips one shared stamped vocabulary: the same plate, border, radius, and mono scale, with the largest shape step reserved for overlays. Run status labels keep a crisp dot.

Move the bar shadow, dot ring, control faces, hover face, and accent face/border into material and elevation tokens, sync the docs theme, and document the surface ladder in the customization reference.
