---
author: rodent-reviewer
created: 2026-12-28T19:43:30Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: client/image.go
side: new
line: 30
blob: c18a4baef9853747eabad2ffa492356b1c34470f
---
Automated review for head `6e580309b2f3` (Non-blocking).

**Local remotes containing a colon are misclassified as SSH.** `ParseSSHRemote` treats any string without `://` that contains `:` as scp-like `user@host:path`. A Windows local remote such as `C:/repos/demo.git` (or any local path containing a colon) therefore matches here and invokes `ssh C ...` instead of reading the sibling repository, so cross-repository resolution via a local remote is broken on Windows. Require an actual SSH scheme/scp host pattern (or detect a Windows drive prefix) before taking the SSH branch.
