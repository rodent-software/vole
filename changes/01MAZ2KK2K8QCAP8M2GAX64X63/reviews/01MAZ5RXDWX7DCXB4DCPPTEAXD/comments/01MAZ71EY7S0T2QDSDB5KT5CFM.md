---
author: rodent-reviewer
created: 2026-12-28T20:56:28Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: client/image.go
side: new
line: 44
blob: 8c224e2aef73a7ea97ebaff4792c18f394fd0eb2
---
Automated review for head `47e820596bee` (Non-blocking).

On Windows, a local `file:///C:/repos/factory.git` remote parses to `u.Path == "/C:/repos/factory.git"`. `filepath.IsAbs` returns false for that leading-slash form, so the following code joins it onto `filepath.Dir(gitDir)` and searches the wrong directory, breaking local sibling image resolution for `file://` remotes on Windows. Normalize the URL path for Windows drive paths before the absolute-path check (and add a Windows test for `file:///C:/...`).
