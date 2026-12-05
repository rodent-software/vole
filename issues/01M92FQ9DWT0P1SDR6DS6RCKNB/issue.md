---
title: "Reach workflow parity across container and Paca executors"
state: open
author: keenan
created: 2026-12-05T06:54:32Z
labels:
  - ci
---
The project goal is portability of Vole workflows across Docker, Podman, nerdctl
and Paca. The `execute.Executor` split is an implementation seam, not a licence
to leave features out of the Paca backend. `Capabilities` should describe only
what macOS cannot express, and every false flag that can be implemented is a
task.

Current Paca gaps against the container backends:

| Workflow feature | Container | Paca now | Target |
|---|---|---|---|
| runs-on / labels | yes | yes | yes |
| steps, env, cwd, timeout, cancellation | yes | yes | yes |
| checkout / `/workspace` | bind | virtiofs | yes |
| cache / `/cache` | bind | virtiofs | yes |
| artifacts, pages, release files | host tree | host tree | yes |
| secrets | env file | now sourced | yes |
| `image:` registry ref | pull/build | prepared local only | pull/assemble macOS image |
| `image-file:` recipe | build Linux image | refused | define VM-recipe semantics |
| memory / CPU limits | cgroups | refused | VM memory/CPU; set Limits |
| `network: bridge` | private bridge | refused (VM has NAT) | provide and advertise |
| services | containers | refused | decide below |
| step user / root | host uid / root flag | guest admin | map explicitly |

Workstreams:
1. Implement every implementable capability in `ci/execute/paca` and remove
   false flags only when the code honours them. Start with Network, Limits,
   memory/CPU mapping, and explicit user/root handling.
2. Make `image:` work for registry macOS images and define what `image-file:`
   means for a VM: likely `from` a prepared image plus guest `run` commands,
   snapshotted into a new image. No schema fork if the existing recipe fields
   can carry it.
3. Decide services. The hard case is an OCI Linux service image: it cannot run
   inside a macOS guest. Recommended: Paca delegates service containers to the
   host container backend, publishes them to the guest, and reports
   Services=true only when that runtime and mapping are available. The
   alternative is macOS service VMs with different images and a schema change.
4. Add parity fixtures that run the same workflow against a container backend
   and Paca, covering image, cache, secrets, artifacts, network, limits,
   services, cancellation and failure status. A feature is done when both pass.

This is not a request to make Paca a Docker CLI clone. It is a requirement that
a workflow written for Vole's contract behaves the same on Paca wherever macOS
can provide the feature. Link #423 (VM backends) and Paca #25.
