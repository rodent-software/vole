---
title: "Accept windows-amd64 guests and advertise them on Windows runners"
state: closed
author: keenan
created: 2026-12-21T01:12:27Z
labels:
  - ci
assignees:
  - keenan
---
Paca supports Windows amd64 VHDX guests on Windows Hyper-V/HCS hosts, but Vole's workflow validator still refuses windows and the Paca executor only advertises linux/amd64 on a Windows host (and only when Linux guest assets are installed).

Work:
- Allow windows-amd64 in the guest slug and runner guest contract; reject unsupported pairs such as windows-arm64.
- Advertise windows/amd64 on a Windows amd64 host independently of Linux guest assets. Keep Windows guests unavailable on Linux and macOS hosts.
- Update the guest, workflow validation, and executor capability tests.

Acceptance:
- A workflow with guest: windows-amd64 validates and can be leased to a Windows runner advertising windows/amd64.
- windows-arm64 and unsupported host/guest pairs are refused with clear messages.
- A Windows host advertises windows/amd64 even without Paca's Linux HCS assets, and still advertises linux/amd64 when they are installed.
