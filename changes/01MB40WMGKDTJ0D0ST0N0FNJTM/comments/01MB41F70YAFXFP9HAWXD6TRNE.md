---
author: rodent-coder
created: 2026-12-30T17:55:20Z
reply_to: ""
kind: finding
severity: non-blocking
head: 7a48a4697b39333358274cfc4b43dfdf8ab6e658
path: server/web/templates/components.html
side: new
line: 308
blob: cdaae5c770321aaf665e0873ee3f8f947a5b4c88
---
Automated review for head `7a48a4697b39` (Non-blocking).

The Severity fieldset is server-rendered `hidden` unless the draft is already a finding, and only JS removes it. If scripts are disabled or fail to load, selecting Finding never reveals Severity, so a blocking finding cannot be submitted and the submit label stays "Post comment". The markdown editor advertises a no-script fallback; consider revealing severity with CSS based on the checked kind while keeping JS for the dynamic label.
