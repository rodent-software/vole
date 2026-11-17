---
title: "Mint a one-use session for each front door connection"
state: merged
author: keenan
base: main
head: e075258f0e4456f654680eeb7ba246e80d6c9a97
head_ref: ssh-session-tokens
closes:
  - 01M7N9HE8HZ84RY9HTHCBGFYNH
created: 2026-11-17T20:27:17Z
merged_base: 5ff8dfc964d8e05c5f5b7a8ec5e5f229178e5e4c
merged_head: e075258f0e4456f654680eeb7ba246e80d6c9a97
merged_by: keenan
merged_at: 2026-11-17T20:54:16Z
---
## Why

#302 is the front door: sshd on 22, Vole behind it. #303 made a verb runnable on something that is not an SSH channel. This is the authentication half — the two commands sshd runs, and the one-use capability that crosses between them — with the mode still switched off until #305 opens the socket.

## What it adds

- **`forge/sshsession`** — a token table on `instance.db` (no new database file, so `config.Databases()` and the backup story do not grow a file to forget). 256 random bits, stored only as a SHA-256 hash, 60 seconds, deleted on first use, `Prune` for a sweeper. `Mint` drops expired rows in the same transaction, so the table is bounded by the last minute of authentication traffic even before #305's ticker exists.
- **`vole ssh-authorized-keys`** — sshd's `AuthorizedKeysCommand`. Resolves `%f` against the roster and then the run-credential table, and prints the client's key back as `restrict,command="<vole> ssh-exec --config … --session <token>" ssh-ed25519 AAAA…`. For an unknown key, a retired account, or an expired credential: no line, no row, exit 0.
- **`vole ssh-exec`** — the forced command. Reads `SSH_ORIGINAL_COMMAND` and `SSH_CONNECTION`, sends one request over `ssh_socket`, copies the streams, and exits with the session's status (including 129).
- **`vole ssh-shell`** — the account's login shell.
- **`internal/sshwire`** — the framed local protocol and its client.
- **`ssh_socket`** — the socket path, absolute-only, shown on the status page.

Both commands are in the reference's **Internal** section beside the hooks, and `docs/cli.md` is regenerated.

## Decisions worth reviewing

**A token is bound to the client endpoint.** It is minted before sshd verifies the signature, and it travels in the forced command's argv where `/proc` shows it to other local users. So the row records sshd's `%C` client address and port, `ssh-exec` sends `SSH_CONNECTION`, and the service compares them. Only the client half is compared: the server half is the same accept, and a NAT or a second listener must not break a good token. A token presented from the wrong endpoint is deleted rather than left alive — it has leaked, and the rest of its minute is not the victim's to lose (the only thing the leak achieves is destroying the session, which is better than reusing it).

**The login shell cannot simply refuse.** sshd runs a forced command *through the user's login shell with `-c`*, which contradicts the note I posted on #268 ("it has nothing to run"). A shell that refused everything would break every front-door command. `ssh-shell` therefore accepts exactly one shape — `<this binary> ssh-exec --config <path> --session <token>`, the line `ssh-authorized-keys` printed — and `exec`s it directly, with no shell in between, refusing everything else including an interactive session. Because of that, `ssh-authorized-keys` refuses a config path containing whitespace instead of quoting it into shell syntax: generating one command with no quoting beats parsing shell words correctly. I will correct #268.

**Read paths do not migrate.** `identity.Open` and `runs.Open` both apply schema; on the path sshd takes before it knows who is connecting that is a write nobody is watching. `identity.OpenReader` and `runs.OpenReader` load and read without creating anything. A missing `runs.db` is "no credentials", not an error; an unreadable one is an error that ends up in sshd's log rather than a silent refusal of every key.

**Fail closed, loudly.** A missing instance database, an unreadable queue, or a config path that cannot be put in a forced command exits non-zero with a message on stderr, which sshd logs. Only "this key has no session" is quiet.

## Verification

- `gofmt -l .` clean; `go vet ./...`, `go build ./...` clean.
- `CGO_ENABLED=1 go test -tags sqlite_fts5 -race -count=1 ./...` — pass.
- `./vole workflow check` — 3 workflows ok.
- `./vole workflow run verify` — **passed, all steps**, in the workflow image.

Tests that matter:

- `forge/sshsession`: spent once, refused and spent from another endpoint, refused at the end of its life, pruned by mint and by sweep, mint needs an account and an endpoint, endpoint normalization (IPv4, IPv6, blanks).
- `internal/sshwire`: frame round-trip at 0, 1 and `MaxFrame` bytes; oversized writes and lengths refused; a full session through `Exec` (input, stdout, stderr, exit 129); a refusal; no socket; a session that ends without a status; the hello keeps its fields.
- `cmd/vole`: a line for an account key that mints an account session and works once; no line and no row for an unknown key, a retired account, and an expired credential; a credential session carrying its repository and run; and **the built binary** under a test socket — streams and exit status through `ssh-exec`, a refused token, a connection with no command never reaching the socket, and `ssh-shell -c` running the printed line while refusing `sh -c`, a foreign binary, a trailing `;`, reordered flags, and an interactive session.
- The status-page test that every TOML field is listed caught `ssh_socket`, which is exactly what it is for.

## Not here

The listener in `vole serve`, the token sweeper ticker, and the configuration that turns the mode on are #305. Packaging and the sshd drop-in are #306, docs and migration #307.

Closes #304. Part of #302.
