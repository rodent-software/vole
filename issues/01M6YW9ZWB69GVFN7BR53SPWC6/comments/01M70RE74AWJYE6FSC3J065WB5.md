---
author: keenan
created: 2026-11-09T18:16:59Z
reply_to: ""
---
Taking this with #239 and #241 as one change: a machine needs all three before it
finishes a job, and the three are one setup script, not three bugs.

Plan:

- Ship the unit with `NoNewPrivileges=false`, and rewrite the sandboxing note
  rather than leaving it contradicting the setting. Rootless podman, Docker, and
  nerdctl all map the caller into the container through setuid `newuidmap` and
  `newgidmap`, so the same rule covers all three runtime options (`--container-runtime`).
- Everything else in the unit stays: `LimitCORE=0` is what keeps a core dump from
  being a copy of the runner's key, and `PrivateTmp`, `UMask`, and `Delegate=yes`
  are not what defeats the mapping.
- `docs/deploy/runner.md` says what the unit trades away and why, so the setting
  is a documented decision rather than a line that looks like an oversight.
