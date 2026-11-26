---
author: keenan
created: 2026-11-26T18:03:47Z
reply_to: ""
---
Decision: jobs never run on the runner host.

The macOS virtualization work has one rule: repository code runs only inside a
container or a VM, never directly on the runner host. A "macOS job" means a job
whose steps run inside a macOS VM (Tart, today), launched by the runner the same
way it launches an OCI container for a Linux job. There is no "native host job"
and there will not be one, so the trust boundary is unchanged and the "not
sandboxed" caveat does not apply.

This closes the "Native macOS jobs (a design decision, not a bug)" half of the
issue. The remaining work is making the runner able to drive a macOS VM behind the
same step-execution boundary it already has for containers.
