---
author: keenan
created: 2026-10-27T21:26:36Z
reply_to: ""
---
Plan, in the order I will land it:

1. **Handshake deadline.** Set a deadline on the accepted connection before
   `NewServerConn`, clear it after, and keep it cleared for the session: a clone
   and a push are legitimately slow, a handshake is not. Configurable as
   `ssh_handshake_timeout_seconds`, default 20.
2. **Connection cap.** `ssh_max_connections` (default 64) is a token per open
   connection. Past it the connection is closed before a handshake, a goroutine or
   a git process can be spent on it, and the accept loop keeps running so the
   listener can never be wedged. The "listener is full" warning is throttled so a
   flood cannot fill the disk with the news.
3. **Channel cap.** Eight session channels per connection, taken from a per-
   connection token channel so a flood is rejected at the channel layer rather
   than spawning a goroutine per request.
4. **Git process cap.** `ssh_max_git_processes` (default 16) bounds git processes
   across every connection, for `git-upload-pack`, `git-receive-pack` and
   `vole-change-merge`. A command waits up to 30 s for a slot, then is told to
   retry instead of parking the session.
5. **Payload bounds.** An exec line over 4 KiB is refused before it is parsed; a
   `vole-runner` request line over 1 MiB ends the session with an error. The
   runner bound is implemented as a per-line reader, so the decoder's internal
   buffering cannot hide an oversized request and a long-lived runner is not
   limited in total.
6. **Host key mode.** Loading an existing host key tightens it to `0600` and says
   so, and a mode that cannot be tightened fails startup. `vole serve` already
   tightens it first; this makes the SSH package safe on its own.
7. **Docs**: configuration table, the status page's read-only view, and the
   operations limits section.

Per-address backoff for repeated unknown keys is deliberately not here: it is a
quota, not a transport bound, and belongs with the abuse controls. Nothing in
this issue should require an operator to tune anything to be safe by default.
