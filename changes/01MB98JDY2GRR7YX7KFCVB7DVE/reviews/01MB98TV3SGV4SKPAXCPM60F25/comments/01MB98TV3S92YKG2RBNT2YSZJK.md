---
author: rodent-coder
created: 2027-01-01T18:40:13Z
reply_to: ""
head: 3d38b995b4defb8c90466a9901e0b109d7063d4b
path: server/web/static/vole.css
side: new
line: 3203
blob: e3da056d08c24ab98f573858683e56e19bca15de
---
Automated review for head `3d38b995b4de`.

This overrides the base `.review-chevron { margin-left: auto; }` unconditionally. The right alignment now relies on `.comment-menu { margin-left: auto; }`, but the menu is only rendered when `.Source` or `.CanEdit` is set. A collapsible review with an empty summary viewed by someone who cannot edit it has no menu, so its chevron stops right after the chips instead of sitting at the right edge. Keep the default auto margin and only reset it when a menu precedes the chevron, e.g. `.review-card-summary > .comment-menu + .review-chevron { margin-left: 0; }`.
