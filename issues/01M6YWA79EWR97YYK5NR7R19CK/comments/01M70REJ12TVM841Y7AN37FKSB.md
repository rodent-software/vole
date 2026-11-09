---
author: keenan
created: 2026-11-09T18:17:10Z
reply_to: ""
---
Taking this with #237 and #239 as one change.

Deciding for the drop-in and keeping the system unit:

- The package ships `/etc/containers/containers.conf.d/50-vole-runner.conf` with
  `[engine] cgroup_manager = "cgroupfs"`.
- A drop-in merges with the distribution's file instead of replacing it, which is
  why this is not `CONTAINERS_CONF`: an operator's own `containers.conf` keeps
  applying, and so do the distribution's defaults.
- System configuration is read for rootless podman too, so it reaches `ci-runner`
  without a file in its home directory, which the package cannot own.
- `Delegate=yes` stays and is now what the setting relies on: the service's cgroup
  subtree is the one `cgroupfs` writes into.
- The user unit with `loginctl enable-linger` alternative goes in the docs as the
  arrangement an operator may choose instead, with the conflict between a lingering
  session's `/run/user/1000` and the unit's `XDG_RUNTIME_DIR=/run/vole-runner`
  written down, since the two cannot both be assumed.
- Docs name what the sd-bus warning looks like and that it changes the outcome, so
  the first `RUN` failing is recognizable.
