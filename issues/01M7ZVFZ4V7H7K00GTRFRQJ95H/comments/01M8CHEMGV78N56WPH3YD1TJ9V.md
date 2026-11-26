---
author: keenan
created: 2026-11-26T18:21:28Z
reply_to: ""
---
`tart exec` verified end-to-end against a booted VM.

I pulled `ghcr.io/cirruslabs/ubuntu:24.04` (3.1 GB compressed, the Linux guest
that carries the Tart Guest Agent), cloned it, ran it headless, and drove it the
way the runner would. Results:

- stdout: captured (`tart exec vm echo hello` → `hello`).
- stderr: written to stderr (redirectable independently of stdout).
- exit status: propagated faithfully — `true`→0, `false`→1, `exit 42`→42.
- stdin: `-i` forwards it (`echo x | tart exec -i vm cat` → `x`).
- no PTY by default (like `docker exec` without `-t`); `-t` is opt-in.
- merged stdout+stderr: works, but the two streams are not strictly interleaved
  (B/stderr can precede A/stdout). The runner already merges both into one log
  writer, so this is acceptable, but sequence-sensitive logs should not rely on
  exact cross-stream ordering.

Differences from `docker exec` the backend must account for:

- Env is not forwarded. `tart exec` has no `--env`/`-e`; the host's `CI`,
  `HOME`, `TMPDIR`, etc. do not reach the guest (guest `HOME=/home/admin`). The
  runner either exports the job env in the command prefix or accepts that VM jobs
  set their own env.
- No `-w`/workdir flag; the guest starts at `/`. The command itself must `cd`.
- Directory sharing is `--dir` (virtiofs), not `--volume`. On a macOS guest it
  auto-mounts under `/Volumes/My Shared Files`; on a Linux guest it must be
  mounted manually (`sudo mount -t virtiofs com.apple.virtio-fs.automount /mnt`).
  Verified both directions: the guest wrote a file through the share and it
  landed on the host owned by the operator (uid 501), so the job tree is writable
  by the guest.

Net: the `ci/container` Tart backend maps `docker exec` → `tart exec` with only
env/workdir passed in the command prefix, and `docker run --volume` → `tart run
--dir`. The OCI-incompatible flags (`--pids-limit`, `--userns`,
`--security-opt no-new-privileges`, `--tmpfs`) have no analogue and should be
refused for VM jobs rather than silently ignored. This confirms option A from the
spike (Tart as a peer runtime); the only remaining unknown specific to a macOS
(not Linux) guest is whether the auto-mount path and agent behave identically,
which needs a Cirrus macOS image (63 GB, out of scope for this spike).
