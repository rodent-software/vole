---
title: "Compact review comment headers and remove duplicate context"
state: closed
author: keenan
created: 2027-01-01T18:09:25Z
labels:
  - web
assignees:
  - keenan
---
Review comments still repeat resolved state and anchor context, and the review card header is split across several rows.

Reduce the clutter:
- Show one resolved indicator per finding by keeping the state chip and removing the duplicate status icon.
- Put the anchor path:line once in the comment/finding header as the link to Files, and remove the duplicate snippet header.
- Move reviewed head/base, revision state, time, and the actions menu into the review card header, and keep the decision note compact.
