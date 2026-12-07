---
title: "Document Paca's PACA_STORE environment variables"
state: open
author: keenan
base: main
head: 5c19598a53ebc42c1ae9b07fabeadd97cac953bb
head_ref: paca-store-env
created: 2026-12-07T02:45:50Z
---
Follow Paca CR #84:

https://rodent.software/paca/changes/01M9768VYNGPR096YF3PNPGW3T

Runner documentation now uses the renamed Paca remote-store variables:

- `PACA_STORE_URL`
- `PACA_STORE_PREFIX`
- `PACA_STORE_CONFIG`

Paca's Git LFS repository remains the transport; the variable prefix now names
the artifact store instead of the implementation. Docs only.
