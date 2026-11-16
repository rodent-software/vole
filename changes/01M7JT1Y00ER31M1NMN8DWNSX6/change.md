---
title: "Move channel forms off the releases page and improve release targets"
state: open
author: keenan
base: main
head: 502119f46893fb21e5c6c5b1d8dc563c31862057
head_ref: release-channel-forms
created: 2026-11-16T18:31:34Z
---
Move channel create and edit from an always-visible form on Releases to focused subpages under /releases/channels. Releases keeps the channel list, the New channel action, per-row edit links, and clear actions.

Use a grouped select for the new-release target: branches and tags are separate optgroups, the default branch is preselected, and editing still shows the fixed commit. The CLI still accepts arbitrary revisions.

Verification: `./vole workflow check` and `./vole workflow run verify` both pass.
