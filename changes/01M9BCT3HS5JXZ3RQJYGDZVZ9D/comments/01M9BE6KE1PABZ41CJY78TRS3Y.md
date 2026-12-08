---
author: keenan
created: 2026-12-08T18:21:06Z
reply_to: ""
---
Follow-up pushed: Vole now calls `paca image commit` for a Linux image-file build and `ci/execute/paca/rootfs.go` is gone. That depends on Paca change #100 (`01M9BE1A119BPGD1M1JBCVA8ZK`), which exports a live guest rootfs and preserves modes on import.

The two changes need to land together: this branch's Linux image-file build requires the Paca commit behavior from #100, and the base-image script no longer repairs modes itself.
