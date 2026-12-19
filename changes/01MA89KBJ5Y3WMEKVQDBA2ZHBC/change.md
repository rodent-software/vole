---
title: "Clean up the repository Images tab"
state: merged
author: keenan
base: main
head: d957ea4bba2393ca41a9f9dfdffb1825e074ab5b
head_ref: images-page
closes:
  - 01MA89JWS2D4H2QW2D0DCBJHKS
created: 2026-12-19T23:18:40Z
merged_base: f7e033ed552de17fba99aaf3afcbeb2b2bc0d719
merged_head: d957ea4bba2393ca41a9f9dfdffb1825e074ab5b
merged_by: keenan
merged_at: 2026-12-19T23:22:15Z
---
Bring the Images tab back in line with the other repository pages.

- Use the standard repository page heading without an inline icon, and a concise page subtitle.
- Render each image as a section with the shared icon heading and a tag count.
- Put tags in a standard panel table with thead/tbody, mobile card rows, wrapped pull references, and a copy button that stays visible.
- Avoid repeating the same value when disk format and boot match.
- Let the empty-state push command wrap on narrow screens.
