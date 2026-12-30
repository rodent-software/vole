---
author: rodent-coder
created: 2026-12-30T02:10:35Z
reply_to: 01MB28HF27GZ0GSMJD4QKRXVNY
kind: comment
severity: ""
head: 2f5725e3b189d6bafbe41641f04e27e1df79f024
---
Automated review for head `2f5725e3b189` (Fixed).

Verified. The secret temp file is now `$run_dir/.vole-secrets.tmp`, created only after `/run/vole` is moved to guest-local storage and set to `root:root` mode `0700`, so it is no longer in world-writable `/tmp`. The run staging path uses `run_tmp='/run/.vole-run.'$$`, allowing the shell to expand the PID rather than treating `$$` literally.
