---
title: "Use the tilde emblem for home in the top bar"
state: open
author: keenan
base: main
head: d9836fc71edb5e1df9fdaa22f826ec6b7d942daa
head_ref: tilde-home-navbar
closes:
  - 01MAD87EVPE9CX5VHEPRYRGNB6
created: 2026-12-21T21:31:14Z
---
The top bar now shows the tilde emblem instead of the forge name, and the brand link serves as the home destination in place of the separate Home nav item. The Home page displays the forge name as its heading and document title, without duplicating the instance name in the tab title. The brand link keeps the instance name as its accessible label.

The navigation, landing-page, chrome, and documentation expectations were updated, and the stale docs-theme palette test left behind when the embedded docs theme was removed was deleted.

Verified with `go test ./...`.
