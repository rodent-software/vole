# Spike B — smart HTTP by driving `git http-backend` as a subprocess

**Question:** does proxying `git http-backend` from Go give correct and fast git
transport, and what breaks at 1 GiB? Specifically: do hook rejections reach the
client, is a client abort safe, and what does a large push cost in memory?

## Method

A Go `net/http` server runs `git http-backend` per request with CGI env
(`GIT_PROJECT_ROOT`, `PATH_INFO`, `REQUEST_METHOD`, `CONTENT_LENGTH`, …), parses
the CGI response headers and streams the body. Real `git` clients push and clone
over loopback against it.

Fixture: 1,024 MiB in 64 files of 16 MiB, generated two ways, each file made
distinct so nothing dedupes:

- **incompressible** — random bytes, xor-varied per file. Worst case for git.
- **compressible** — repeating text. Closer to real source.

Scenarios: hook rejection, incompressible push, compressible push, chunked
upload (`http.postBuffer=1MiB`), client abort mid-push, clone.

## Results

| Scenario | Payload | Wall | Rate | Notes |
|---|---|---|---|---|
| `hook-rejection` | 1,024 MiB | — | — | `pre-receive` message reached client verbatim; ref did not move |
| `large-push` (incompressible) | 1,024 MiB | 28.1 s | **36.4 MiB/s** | peak git-child RSS **1,134 MB**, 4 children |
| `large-push` (compressible) | 1,024 MiB → 7 MiB on disk | 6.8 s | **149.6 MiB/s** | same transport, 4.1× faster |
| `chunked-upload` (1 MiB postBuffer) | 1,024 MiB | 28.1 s | 36.4 MiB/s | 1 chunked request, **48.9 MiB spooled to disk** |
| `client-abort-mid-push` | — | — | — | **no ref created**, 0 orphaned git children, 0 leaked spool files |
| `clone` | 1,024 MiB | 8.7 s | **117.5 MiB/s** | 3.2× faster than the same data pushed |

## Findings

1. **It works.** Hook stderr propagates verbatim to the client
   (`remote: POLICY: push rejected by vole`), a rejected push leaves the ref
   untouched, and an aborted push creates nothing. No correctness compromise
   from using the CGI subprocess.
2. **The 36 MiB/s figure is zlib, not the proxy.** The same 1 GiB goes at
   149.6 MiB/s when compressible and 36.4 MiB/s when random. So the transport
   isn't the bottleneck — pack compression is. Do not read 36 MiB/s as "Vole's
   push speed"; read it as "worst-case for already-compressed binaries".
3. **Push costs ~3.2× clone** on identical data (28.1 s vs 8.7 s). `receive-pack`
   must index a pack it has never seen; `upload-pack` only streams. This is git's
   asymmetry and there is no reason to fight it.
4. **Memory is the real constraint.** A single 1 GiB push peaked at **1,134 MB**
   of git-child RSS. Two concurrent pushes of that size would put a 2.5 GB hole
   in a small box. Push size must be capped and concurrent pushes bounded.
5. **Chunked upload is not theoretical.** With git's default `postBuffer` of
   1 MiB, a chunked request arrives and `Content-Length` is absent — CGI cannot
   proceed without a length, so the body has to be spooled. Observed cost was
   48.9 MiB of temp space for a 1 GiB push, not a full second copy, but it is
   unbounded per concurrent push and must be capped.
6. **Abort cleanup is the sharp edge.** Killing only the `git push` parent left
   `git-remote-https` running and *the push completed anyway*. Only killing the
   process group produced a real abort. On the server side the equivalent hazard
   is a half-received pack that still moves a ref — `receive-pack` already
   refuses that, which is why the abort scenario shows no ref.
7. Temp files are cleaned on abort (0 leaked), but that path only runs if the
   handler notices the disconnect. A crash or SIGKILL would orphan them, so a
   startup janitor is still needed.

## Decision

- Phase 1 transport is **smart HTTP via `git http-backend` subprocess**. SSH can
  wait; this is correct and fast enough.
- **Chunked request handling is required, not optional.** Spool to a temp file,
  set `CONTENT_LENGTH`, stream from disk, delete on completion *and* on error.
- Add a **maximum push size** (default 1 GiB) and a **concurrency semaphore** for
  push operations. Without both, memory is unbounded by client behaviour.
- Add a **spool janitor** on startup for temp files orphaned by a hard crash.
- Document that operators should raise `http.postBuffer` client-side for large
  pushes; the server must keep working if they don't.

## Caveats

- Loopback measurement, warm page cache, local NVMe. Network numbers will be
  lower; the push/clone ratio should hold.
- The split between the chunked request (48.9 MiB) and the rest of the 1 GiB
  transfer was **not** investigated further — the counters are reliable, the
  reason git splits it this way is inferred, not measured.
- Peak RSS is the sum across matching git children (`receive-pack`,
  `index-pack`, `pack-objects`, `http-backend`) sampled every 100 ms, so a
  shorter spike could be missed.
- Single push at a time. Concurrent-push behaviour is untested and is exactly
  what the size cap and semaphore are there to make predictable.

## Reproduce

```sh
go run ./smart-http -sizemb 1024
```
