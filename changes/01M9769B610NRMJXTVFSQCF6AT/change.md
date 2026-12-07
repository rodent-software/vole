---
title: "Document Paca's PACA_STORE environment variables"
state: open
author: keenan
base: main
head: 4df0a2dc619f41f80ce65e5a309abf7ee99a0d89
head_ref: paca-store-env
created: 2026-12-07T02:45:50Z
---
Follow Paca CR #84:

https://rodent.software/paca/changes/01M9768VYNGPR096YF3PNPGW3T

Runner documentation now matches Paca's short CLI flags:

- `PACA_REMOTE` → `--remote`
- `PACA_PREFIX` → `--prefix`
- `PACA_HOME` → `--home`

The multi-repository mapping is `<PACA_HOME>/remotes.json`; there is no separate
config-path variable. Docs only.
