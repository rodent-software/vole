---
title: "Use the tilde emblem for home in the top bar"
state: merged
author: keenan
base: main
head: d9836fc71edb5e1df9fdaa22f826ec6b7d942daa
head_ref: tilde-home-navbar
closes:
  - 01MAD87EVPE9CX5VHEPRYRGNB6
created: 2026-12-21T21:31:14Z
merged_base: 0b7cec5b105dfc526fbd5660e6c2f74caabde61f
merged_head: d9836fc71edb5e1df9fdaa22f826ec6b7d942daa
merged_by: keenan
merged_at: 2026-12-21T21:34:38Z
---
The top bar now shows the tilde emblem instead of the forge name, and the brand link serves as the home destination in place of the separate Home nav item. The Home page displays the forge name as its heading and document title, without duplicating the instance name in the tab title. The brand link keeps the instance name as its accessible label.

The navigation, landing-page, chrome, and documentation expectations were updated, and the stale docs-theme palette test left behind when the embedded docs theme was removed was deleted.

Verified with `go test ./...`.
