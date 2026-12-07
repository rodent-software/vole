---
title: "Match Paca runner variables to the CLI flags"
state: merged
author: keenan
base: main
head: 4df0a2dc619f41f80ce65e5a309abf7ee99a0d89
head_ref: paca-store-env
created: 2026-12-07T02:45:50Z
merged_base: 9aa319e7728dfb2c6131fe946b30d55418006059
merged_head: 4df0a2dc619f41f80ce65e5a309abf7ee99a0d89
merged_by: keenan
merged_at: 2026-12-07T03:02:03Z
---
Follow Paca CR #84:

https://rodent.software/paca/changes/01M9768VYNGPR096YF3PNPGW3T

Runner documentation now matches Paca's short CLI flags:

- `PACA_REMOTE` → `--remote`
- `PACA_PREFIX` → `--prefix`
- `PACA_HOME` → `--home`

The multi-repository mapping is `<PACA_HOME>/remotes.json`; there is no separate
config-path variable. Docs only.
