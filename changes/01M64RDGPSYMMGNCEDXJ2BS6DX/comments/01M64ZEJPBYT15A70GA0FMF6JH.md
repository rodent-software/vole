---
author: keenan
created: 2026-10-29T23:20:47Z
reply_to: ""
---
The live local instance is migrated and its history is rewritten.

- Backups: pre-migration data and bare repo at `/home/keenan/vole-backups/vole-data-20261029-161801.tar.gz` and `vole.git-20261029-161801`; post-migration `runs-post-20261029-162031.db` and `vole.git-post-20261029-162031.tar.gz`.
- Imported 126 attempts (651 step results, 125 logs and attestations) into `runs.db`.
- Rewrote the forge repository `vole` branch: 331 commits to 205, removing only `runs/`. Issue/request addition order is identical (120 paths), the tree has no `runs/`, old objects were pruned, and `git fsck` is clean. The bare repo went from 23 MB to 2.9 MB.
- Force-fetched the local clone and `origin/vole` to `49bc113`, rebuilt `./vole`, and restarted the server and runner on `59badc6`.
- Verified issue numbering (#79/#80/#81 unchanged), CR #83 head `59badc6`, old run pages and step logs from `runs.db`, and a clean `index rebuild` that leaves `runs.db` untouched.

The repo-root `./vole` was still the old build; it has been rebuilt from this branch, because its `index rebuild` would have emptied the finished-run rows. Existing clones or mirrors of the forge need a re-clone or a forced `vole` ref update.
