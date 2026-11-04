---
author: keenan
created: 2026-11-04T17:23:29Z
reply_to: ""
---
Implemented as change request #185 (`01M6KSCBCBZMWGPK1SATZ81HSE`), landing-ready
and waiting for an approval from another account.

What landed against the design:

- `jobs.<id>.services` with `image` and literal `env`; at most three, registry
  references only, and the service name is the network hostname.
- The job must declare `network: bridge`. The runner creates one user-defined
  network per attempt, starts services with aliases, then starts the job on the
  same network.
- Services start after the image resolves and before the first step. A service that
  exits early fails the job with its output. The job stops before artifacts; the
  services and network are removed on every path, and a killed runner's leftovers
  are cleaned by label on the next start.
- Failed, timed-out, and canceled attempts carry the tail of each service's output
  under `=== service <name> ===`; passing runs drop it.
- Services are pinned in the run row and lease, and the run page names them.
- The local run starts the same services on the same kind of network, and refuses
  the same combination.

The open questions are decided in the change: the job's uid, no secrets for a
service, no readiness command in this slice, and the runner's resource flags apply
per container. The postgres example works as an unprivileged user by pointing
`PGDATA` at `/tmp`.

`vole workflow check` and `vole workflow run verify` pass, including the race suite.
I also ran the local command against Docker with `nginxinc/nginx-unprivileged:alpine`
and `postgres:17-alpine`; both were reached by name and left nothing behind.
