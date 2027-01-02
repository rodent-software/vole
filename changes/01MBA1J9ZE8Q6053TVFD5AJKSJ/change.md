---
title: "Harden runner operation timeouts, cleanup, and retries"
state: merged
author: keenan
base: main
head: 95435603143781f083da6ed42ebbc96e1440eae5
head_ref: fix/harden-runner-operations
created: 2027-01-02T01:52:28Z
merged_base: d58d050a340b64e60bb2d42e1ccac211bb9c813a
merged_head: 95435603143781f083da6ed42ebbc96e1440eae5
merged_by: keenan
merged_at: 2027-01-02T01:58:03Z
---
Hardening pass for the runner failures seen during CI:

- Every Paca operation now has a deadline and runs through the lease heartbeat, including VM create, workspace copy in/out, guest hardening, and image builds. Cancellation, timeout, or lease loss kills the Paca process tree.
- Transient VM boot failures (`VM host exited during boot`, guest-agent timeouts, control timeouts/resource pressure) are retried once after removing the failed VM; deterministic failures still fail immediately.
- `Reconcile` now skips VMs owned by active slots and runs periodically as well as at startup so crashed/expired jobs do not leave guests running. The Paca list call itself is bounded.
- `verify` and `web-ui` jobs retry a failed attempt once with a 30s backoff.
- Runner docs describe the operation deadlines, cleanup, reconciliation, and retries.
