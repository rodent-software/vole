---
author: keenan
created: 2026-11-18T17:18:39Z
reply_to: ""
---
Preview is live on rodent.software: https://rodent.software/vole/releases

Built from 1999687 with the release tags (`libsqlite3,sqlite_fts5`) in the verify container, version `0.2.0+preview.1999687`. The live service was restarted onto that binary; the previous `main` binary is kept at `/root/vole-main-5baf4e7` and restoring it is one copy plus `systemctl restart vole`.
