---
title: "Clean up the repository Images tab"
state: closed
author: keenan
created: 2026-12-19T23:18:25Z
labels:
  - web
---
The repository Images tab does not use the same presentation as the other list pages.

- The page heading carries an inline icon, unlike every other repository tab heading.
- Image group headings render as bare `<code>` chips instead of the shared content section heading, and the platform cell repeats the same value when disk format and boot are both `rootfs`.
- The tag tables have no `<thead>`/`<tbody>` wrappers and do not use the mobile card table treatment, so on narrow screens the Updated and Pull columns are clipped off the panel.
- The empty-state push command is clipped horizontally on mobile.

Use the standard page heading, a consistent section heading with icon and tag count, the standard panel table with mobile cards, deduplicate the platform meta, and let the example command wrap.
