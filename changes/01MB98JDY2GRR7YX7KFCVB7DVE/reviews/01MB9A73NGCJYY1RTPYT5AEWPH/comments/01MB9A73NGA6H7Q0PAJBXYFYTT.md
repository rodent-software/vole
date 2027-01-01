---
author: rodent-coder
created: 2027-01-01T19:04:23Z
reply_to: ""
head: 69c1f55eba629d2936fccf1670a69d88a4e3b53a
path: server/web/templates/components.html
side: new
line: 309
blob: 2afc6b2b6a3101bb4f44dc47c23a8172ca48e609
---
Automated review for head `69c1f55eba62`.

When `$collapsible` is true (older-revision findings), this renders `comment_tools` inside `<summary class="review-finding-summary">`. `comment_tools` contains the Resolve/Reopen form, Reply button, and action menu, so those interactive controls are now nested inside the disclosure summary itself. That is nested interactive markup inside the summary's button role (problematic for assistive tech), and controls that don't call `preventDefault()` on click—notably the Resolve/Reopen submit button—can also toggle the `<details>` in browsers that propagate clicks from interactive summary descendants. Keep the action controls outside `<summary>` while preserving the compact header layout.
