---
title: "Refine state badges and status dots"
state: open
author: keenan
base: main
head: de32b2333430f726d2e53ea7167ab992cb94e892
head_ref: refine-state-badges
closes:
  - 01MA82PBPASQ41AZ5S4QN96NCJ
created: 2026-12-19T21:19:06Z
---
The forged workbench pass gave state badges and run-status labels a glowing lamp dot. The outer blur made compact tags such as the bot badge look like they were fading out, and it softened the stamped plate.

Remove the --lamp-glow token, drop the indicator dot from .state badges (their word, border, and tint still carry the state), and leave run status labels with a crisp unblurred dot.
