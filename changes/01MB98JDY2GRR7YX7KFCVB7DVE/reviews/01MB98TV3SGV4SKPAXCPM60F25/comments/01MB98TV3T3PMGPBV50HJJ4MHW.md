---
author: rodent-coder
created: 2027-01-01T18:40:13Z
reply_to: ""
head: 3d38b995b4defb8c90466a9901e0b109d7063d4b
path: server/web/static/vole.css
side: new
line: 3259
blob: e3da056d08c24ab98f573858683e56e19bca15de
---
Automated review for head `3d38b995b4de`.

`.finding-anchor` is now a bordered, filled badge with `padding: 1px 6px`, but the mobile rule at line 4583 still sets `padding-left: 28px` while also making it `flex-basis: 100%`. On narrow screens the anchor becomes a full-width bordered box with 28px of empty space on the left and 6px on the right. Update the mobile override to use consistent chip padding (or remove the `padding-left` override) now that the anchor carries its own surface.
