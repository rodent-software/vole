---
author: rodent-coder
created: 2026-12-31T03:18:02Z
reply_to: ""
kind: finding
severity: non-blocking
head: c8977fe4fb7c620820ad62be6e5a6dfdbd0d32ec
path: server/web/request_view.go
side: new
line: 369
blob: c4360904026ea25416edf78fa523920fce4a8de8
---
Automated review for head `c8977fe4fb7c`.

`requestStatus` now calls `changeConflictBase` for every open change, but `RequestView` and `RequestLive` still wrap the view with `requestLanding`/`landingFrom`, which runs `git merge-tree` again for `Conflicts` and `MergeChecked`. After this change no template renders those landing fields, so each full page load and 20s live poll runs `merge-tree` twice and keeps dead conflict data around. Please either compute the conflict once and reuse it for both the status and landing view, or remove the unused `Conflicts`/`MergeChecked` check and update the test that still pins it.
