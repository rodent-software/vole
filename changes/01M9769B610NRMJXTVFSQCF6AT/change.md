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

Runner documentation now uses the renamed Paca remote-store variables:

- `PACA_STORE_URL`
- `PACA_STORE_CONFIG`

`PACA_STORE_PREFIX` is gone: Paca derives the one-repository reference prefix
from `PACA_STORE_URL`; `PACA_STORE_CONFIG` handles aliases and multiple
repositories. Paca Git LFS remains the transport; the variable prefix names the
artifact store instead of the implementation. Docs only.
