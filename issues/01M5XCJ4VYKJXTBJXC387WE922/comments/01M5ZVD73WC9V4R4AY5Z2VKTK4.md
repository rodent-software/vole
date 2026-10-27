---
author: keenan
created: 2026-10-27T23:33:56Z
reply_to: ""
---
Working through this in two change requests, because the two halves fix
different failures and review better apart.

**1. Trust the channel, validate the payload** (in review)

- Host-key verification on by default for every SSH call the client makes —
  the runner's control channel, git's own clone/fetch/push, and the LFS
  transfer — with `--known-hosts <path>`, `VOLE_KNOWN_HOSTS`, and an explicit
  `--insecure-host-key` / `VOLE_INSECURE_HOST_KEY` for tests. Our options are
  placed before any configured ones, because ssh takes the first value: a
  `GIT_SSH_COMMAND` in the environment can no longer turn the check off.
  The test suite opts out explicitly rather than learning to trust everything.
- The runner re-validates every field of a leased job before it acts on it:
  repository name, commit id, ref, branch, tag, run id, attempt, workflow and
  job names, image or image-file + pinned digest, steps, artifact patterns,
  pages path and environment. A malformed payload stops the runner with the
  reason instead of being turned into a path or a container argument.
- The artifact and pages path rules move into `ci` so the push-time check and
  the runner use the same code, rather than two copies that can drift.

**2. Bound what a job can consume** (next)

- Logs become a bounded spool on the runner instead of a `strings.Builder` for
  the whole attempt, then one ordinary LFS upload at the end. Nothing about the
  server changes, and no log bytes go anywhere except the LFS object store.
  The current path is worse than "in memory": the attempt is buffered in RAM,
  written to a temp file, then read twice by the transfer (once to hash, once to
  send). A spool fixes that and gives the cap a natural place to stop.
- Caps for artifact count, total artifact bytes and per-run disk; contributor
  caches keyed by account or tip; image builds rootless and pinned by digest,
  with build-time network access documented.

Deliberately **not** doing: streaming logs to the server through a new append
verb. A log's content-addressed id cannot be known until it is complete, so
"stream into LFS" means either a local spool uploaded once at the end (what
part 2 does) or uploading fixed-size chunks as ordinary LFS objects during the
run and naming the chunk list in the record. The second is a protocol and record
change with a real decision attached (live logs, partial logs from a runner that
died), so it belongs in its own issue rather than in a hardening pass.
