---
title: "Show complete runner capabilities and network on Admin → Runners"
state: closed
author: keenan
created: 2026-12-22T22:01:05Z
labels:
  - bug
  - ci
  - web
assignees:
  - keenan
---
The Admin → Runners table does not reliably show a runner's guest pairs and does not show the network mode it was started with, so a misconfigured runner (for example a Windows runner restricted with --guest linux/amd64, or one without --network bridge) looks healthy and idle.

Expected:
- Record labels, guests, and network for a runner session from its first ping and every lease request, even when it leases a job immediately.
- Display the network setup (bridge or none) beside each connected runner on Admin → Runners.
- Keep all advertised guest pairs visible, including windows/amd64 and linux/amd64.
- Correct the Windows deployment examples so they do not restrict a Windows runner to Linux jobs.
