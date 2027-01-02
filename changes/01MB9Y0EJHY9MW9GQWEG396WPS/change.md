---
title: "Pin UI review job to loop-guarded worker image"
state: merged
author: keenan
base: main
head: c42e015ec3333ea106293b282fdd4eeedad2f9a0
head_ref: chore/ui-review-pin-a429f616
created: 2027-01-02T00:50:17Z
merged_base: 049dbb97145a0bc2051709cc7138f48672ca7490
merged_head: c42e015ec3333ea106293b282fdd4eeedad2f9a0
merged_by: keenan
merged_at: 2027-01-02T01:01:51Z
---
Bump the UI review workflow pin to lemming `a429f616`: the loop guard uses the new review history from `vole change threads --format json`, and the shared worker image carries Vole CLI `agent-cli-049dbb97`. The deployed forge server now exports `VOLE_LIBRARY_COMMIT`, so shared jobs build the exact pinned lemming commit instead of whatever is on main at run time.
