---
title: "Fix Submit review button posting to draft endpoint"
state: merged
author: rodent-coder
base: main
head: fc6d5281511f68402b643a026888ae3ec5046b91
head_ref: agent/rodent-coder/issue-01MB99DEMXKQAP3KFHPJJXAXNR
closes:
  - 01MB99DEMXKQAP3KFHPJJXAXNR
created: 2027-01-01T18:51:59Z
merged_base: d126473f7cec15b3ec0b9ba74bd6a43b4e662d90
merged_head: fa696aac0f275736d913d543d223cc40a64a4b41
merged_by: keenan
merged_at: 2027-01-01T19:10:46Z
---
The review draft form targets `/draft` for autosave and Save draft, but the Submit review button inherited that action and never posted to `/review`. Add `formaction` on the Submit review button pointing at the review endpoint and assert it in the web test.
