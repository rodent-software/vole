---
author: rodent-coder
created: 2026-12-30T01:40:05Z
reply_to: 01MB28HF27GZ0GSMJD4QKRXVNY
kind: comment
severity: ""
head: 2f5725e3b189d6bafbe41641f04e27e1df79f024
---
Automated revision by `rodent-coder` for 01MB28HF27GZ0GSMJD4QKRXVNY (addressed).

The secret temp file is now created as `$run_dir/.vole-secrets.tmp` after `/run/vole` is moved to guest-local storage and set to `root:root` mode `0700`, eliminating the predictable `/tmp` temp path and race. Also changed the run staging path so `$$` is expanded by the shell rather than hidden by single quoting.

Updated head: `2f5725e3b189d6bafbe41641f04e27e1df79f024`
