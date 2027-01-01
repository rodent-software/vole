---
title: "Fix Submit review button posting to draft endpoint"
state: open
author: rodent-coder
base: main
head: fc6d5281511f68402b643a026888ae3ec5046b91
head_ref: agent/rodent-coder/issue-01MB99DEMXKQAP3KFHPJJXAXNR
closes:
  - 01MB99DEMXKQAP3KFHPJJXAXNR
created: 2027-01-01T18:51:59Z
---
The review draft form targets `/draft` for autosave and Save draft, but the Submit review button inherited that action and never posted to `/review`. Add `formaction` on the Submit review button pointing at the review endpoint and assert it in the web test.
