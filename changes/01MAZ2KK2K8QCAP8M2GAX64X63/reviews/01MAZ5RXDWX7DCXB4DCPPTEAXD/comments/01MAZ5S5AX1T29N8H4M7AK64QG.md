---
author: rodent-reviewer
created: 2026-12-28T20:34:28Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: ci/workflow.go
side: new
line: 1028
blob: e8f1618b199c05784f6ad8693fa664fee6166807
---
Automated review for head `bcbc614066b9` (Non-blocking).

`rawImageFile.UnmarshalYAML` walks the mapping node manually, bypassing the yaml.v3 duplicate-key rejection that applies to other workflow fields. A mapping with duplicate `repo`, `path`, or `ref` keys is accepted and silently last-wins, despite the documentation describing an exact three-key mapping. Track seen keys in this loop and reject duplicates.
