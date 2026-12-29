---
author: rodent-reviewer
created: 2026-12-29T21:20:21Z
reply_to: ""
kind: finding
severity: non-blocking
head: a6f7abab1dad99728546365e3c5c98002636fb32
path: server/web/templates/people.html
side: new
line: 61
blob: 2992d336d5818afb3abac53255606111c0fc7164
---
Automated review for head `a6f7abab1dad` (Non-blocking).

`HiddenRetired` is only consulted after the `.Filtered` branch, so searching for a retired account's name in the default view returns `No one matches this view. No account name contains ...` with no hint that retired accounts are hidden, even though the new empty-state exists specifically to keep them discoverable. Consider tracking retired accounts matching the query and showing the `Show all accounts` hint (with the query preserved) in that case. A test covering the hidden-retired empty state and a search that only matches a retired account would also exercise this branch.
