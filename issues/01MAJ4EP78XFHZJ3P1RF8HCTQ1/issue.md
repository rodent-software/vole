---
title: "Update runner Paca binaries to v0.3.1 so macOS runners can build Linux images"
state: closed
author: keenan
created: 2026-12-23T19:01:08Z
labels:
  - bug
  - ci
assignees:
  - keenan
---
The runners still have Paca 0.3.0 installed (rodent-1, rodent-mini, and keenan-pc all report `paca 0.3.0`). Linux image-file jobs that land on a macOS runner fail during Set up runner:

```
paca: image commit is not supported for Linux rootfs runs on macOS; the overlay is discarded with the VM
```

Observed in Vole verify run 01MAHXCD4TA9BJMZ0NCK9TDJKV (branch direct-paca-image-locators) and Paca verify run 01MAJ20A97XYW11F70E63M6SK0 (branch fix/linux-rootfs-commit-darwin).

Paca v0.3.1 includes the macOS Linux rootfs commit implementation and is published on the stable channel. Install the v0.3.1 paca binary (and matching Linux guest assets) on the runners, or restrict Linux image-building jobs away from macOS runners until they are upgraded.
