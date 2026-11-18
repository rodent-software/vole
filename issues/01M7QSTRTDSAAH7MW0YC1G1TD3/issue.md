---
title: "Split the releases page into Channels and Releases sections"
state: closed
author: keenan
created: 2026-11-18T17:03:51Z
labels:
  - web
assignees:
  - keenan
---
The releases page shows channels in a padded card with an `h2`, then the tag
list as a bare panel with no heading, so the two lists read as one block. The
channel list's empty state is a bare muted line while the releases list uses
`.empty-state`, and the release page's Files region uses a bare muted line too.

Make the page two clear sections:

- **Channels** and **Releases** each have their own heading and own list.
- The empty channels, empty releases, and empty Files regions use the same
  `.empty-state` shape as other lists in the web UI.
- The empty Files state does not repeat the "Manage files" action already in
  the page head.
