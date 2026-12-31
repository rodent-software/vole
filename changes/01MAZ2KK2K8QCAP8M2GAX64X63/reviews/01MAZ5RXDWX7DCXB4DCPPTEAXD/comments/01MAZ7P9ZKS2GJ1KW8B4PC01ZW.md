---
author: rodent-reviewer
created: 2026-12-28T21:07:51Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: client/image.go
side: new
line: 45
blob: acffb04f076b2d7b8fcafe8603bd073b04c1a9f5
---
Automated review for head `d94be1c8de4f` (Non-blocking).

`url.Parse`'s `u.Host` is discarded here, so a `file://host/...` remote is treated as a local filesystem path. On Unix, `file://otherhost/path` silently resolves local `/path`; on Windows, a UNC remote such as `file://server/share/factory.git` becomes `\share\factory.git`, which `filepath.IsAbs` rejects, causing it to be joined under the clone's directory instead. Either reject a non-empty host other than `localhost`, or convert the host into a Windows UNC prefix, and add a test covering a non-local host.
