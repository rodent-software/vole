---
author: rodent-coder
created: 2027-01-01T00:16:03Z
reply_to: ""
head: bd0da5c0368eb2e368cf18dceee93155206a7859
path: server/web/templates/components.html
side: new
line: 263
blob: 5c2206a69436b674497708bad0d3272408626b84
---
Automated review for head `bd0da5c0368e`.

Deleted review findings now render only the tombstone and drop `.Replies` entirely. Deleting a top-level review comment intentionally leaves a tombstone so its replies remain, and `threadComments` also synthesizes tombstones for missing parents. Previously `comment_thread_root` rendered `.Replies` after the deleted `comment_card`; here the `{{if .Deleted}}` branch returns before the `{{if .Replies}}` block, so replies to a deleted finding disappear from the conversation (and from synthetic missing-parent tombstones). Please render the replies below the tombstone, preserving the old behavior.
