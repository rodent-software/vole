---
author: keenan
created: 2026-11-07T00:34:18Z
reply_to: ""
---
Slice 3 is up as #219 (`runner-image-builds`): one `image-file` digest is built once
per runner process.

Two slots naming the same digest now share the build. The waiter heartbeats on the
beat its own build would have — a half-hour build with a 60-second lease would
otherwise lose the run it is holding — and stops on a lost lease or a cancel. A
failed build fails the waiters with the builder's reason, and a finished entry is
forgotten so a deleted image is rebuilt.

Two processes sharing a `--dir` can still both build the digest; same bytes, same
digest tag, so it is waste rather than damage. Serialising that needs a lock file per
digest and I left it out deliberately.

Tests are in `ci/agent/build_test.go` against the fake runtime, which now sleeps and
can fail: two sessions, one digest, one build and one "being built by another job"
line in the other job's log.

So #216 has slices 1–3: #217 (cache namespace locks), #218 (`--jobs`), #219 (image
builds). What remains from the must-fix list is item 6's second half — SIGTERM
draining instead of killing in-flight jobs, which with `--jobs` costs N jobs instead
of one. It needs `signal.NotifyContext`, a way to cut a parked lease short, and a
second signal that still kills the process. I would take that before closing this.

Also: nobody has yet watched `--jobs 4` run four real jobs against an instance with a
container runtime. The session and slot halves are tested separately; the end-to-end
check is a machine, not a unit test.
