---
title: "Local workflow run on Windows does not advertise Linux HCS guests and checks stale Linux VMM assets"
state: closed
author: keenan
created: 2026-12-16T22:51:07Z
labels:
  - bug
  - ci
  - cli
---
`vole workflow run docs -j docs` on a Windows 11 host with a working Paca install fails before booting:

```
vole: job docs runs on linux/amd64, but this run offers none; use --platform linux --architecture amd64 to override
```

`ci/execute/paca.Executor.hostGuests()` only advertises guests on `darwin` and `linux`. Windows advertises nothing even though Paca's Windows/HCS path runs `linux/amd64` rootfs guests. The comment still says "Windows is not a guest Paca can start yet".

After overriding with `--platform linux --architecture amd64`, `checkLinuxAssets()` expects Linux-host assets that do not match Paca on Windows:

- It looks for `<home>/assets/linux/initramfs.cpio.gz`, but `paca assets install-linux` on Windows writes `<home>/assets/linux/paca-initramfs.cpio.gz` (`linuxhcs.InitramfsName`).
- It requires a `cloud-hypervisor` binary or `PACA_CLOUD_HYPERVISOR` path, but HCS direct-kernel boot does not use Cloud Hypervisor. This check is also stale on Linux hosts after `cacf10e` replaced Cloud Hypervisor with the built-in direct KVM VMM for linux/amd64 and linux/arm64; Paca's `scripts/install-linux-assets.sh` now explicitly says no cloud-hypervisor is needed for those architectures.

To run the docs job locally on Windows I had to override the platform and set `PACA_LINUX_INITRAMFS` plus point `PACA_CLOUD_HYPERVISOR` at an arbitrary existing file, in addition to `--memory 8G` for the verify image rootfs (that memory issue is filed in paca#173).

`hostGuests()` should advertise `linux/amd64` on Windows when Paca's Linux HCS assets are installed, and `checkLinuxAssets()` should accept `paca-initramfs.cpio.gz` and not require Cloud Hypervisor on architectures served by the direct VMM.
