---
title: "Skip UI review trigger on main pushes"
state: open
author: keenan
base: main
head: d6b973c57cb25d7616d0f1dc59124f7e500204a7
head_ref: chore/ui-review-ignore-main
created: 2027-01-02T02:47:17Z
---
Use the new workflow-run branch filter to exclude `main` from the UI Review trigger. Main pushes still run Web UI browser/visual checks, but UI Review no longer queues a VM and skips because no change request exists.
