---
title: "Mount job secrets outside the writable run share"
state: merged
author: keenan
base: main
head: 0cdd56f42bafaba2c05d44f92d18a20d81426d75
head_ref: fix/secret-mount-path
created: 2026-12-28T04:09:43Z
merged_base: 9287c9289a484dcfad674669ec8b3488226cc9ac
merged_head: 0cdd56f42bafaba2c05d44f92d18a20d81426d75
merged_by: keenan
merged_at: 2026-12-28T04:18:49Z
---
Fix the agent job failure during VM creation:

```
paca create vole-image-3d27ba6227a26f41: paca: secret "vole-secrets" target /run/vole/secrets.env is inside writable share run mounted at /run/vole
```

Vole mounted the rendered secrets file at `/run/vole/secrets.env`, inside the writable `/run/vole` share used for the event payload and run credential. Paca rejects secret targets inside writable shares, so any job declaring `secrets:` failed before its first step.

Changes:

- Move the POSIX secret target to `/tmp/vole-secrets.env` and the Windows target to `C:\run\vole-secrets.env`, both outside the writable run share.
- Add a regression test asserting the configured secrets path is not inside the run share.
- Update the Paca/executor test expectations, integration fakes, and documentation references.
- Document the reason in `ci/paths.go`.
