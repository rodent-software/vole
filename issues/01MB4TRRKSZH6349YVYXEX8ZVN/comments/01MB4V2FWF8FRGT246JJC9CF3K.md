---
author: rodent-coder
created: 2026-12-31T01:22:46Z
reply_to: 01MB4TSCA4PGYR9B289WDPGZDV
kind: ""
severity: ""
head: ""
---
## HTTPS-only forge endpoints and public-key auth

I looked through the current transport/auth split. Today HTTPS is read-only for public repositories, while SSH carries every authenticated write and most instance APIs:

- **Git reads over HTTPS**: `server/githttp` runs `git http-backend` for `git-upload-pack`, anonymous only (`a.Can("", access.Read)`). Pushes are explicitly rejected by `IsPush`.
- **Git writes over SSH**: `server/ssh` resolves the presented key with `Identity.Lookup(fp)` and run credentials with `Runs.RunCredential(fp, now)`, then runs `git-receive-pack` with `VOLE_ACTOR` / `VOLE_KEY_ID`.
- **LFS**: HTTPS serves anonymous downloads; `LFSBatch` refuses `upload`, and `git-lfs-transfer`, including locks, is SSH-only.
- **CLI and runner**: `vole-whoami`, `vole-roster`, `vole-admin`, `vole-secret`, `vole-channel`, run verbs, passkey enroll, and the `vole-runner` JSON stream all execute over the SSH transport. Metadata writes from `vole issue` / `vole change` are Git pushes to the `vole` branch, so they also currently require SSH.
- **Client assumptions**: `ParseSSHRemote`, `SSHTarget`, `AdminTarget`, `RepoURL`, `DialTransfer`, and the runner's `dialRunner` all reject non-`ssh://` remotes; `cmd/vole/main.go` and the runner inject `GIT_SSH_COMMAND`.

There are two realistic designs.

---

## Option 1: Tunnel SSH over HTTPS (smallest change, keeps everything)

Expose an HTTPS endpoint such as `wss://forge.example.com/-/ssh` (or a websocket-style `Upgrade` on port 443) that, after TLS and HTTP upgrade, hands the raw byte stream to the existing SSH server. On the server this is mostly a transport wrapper: expose the existing connection handler in `server/ssh` on an upgraded `net.Conn`, or proxy the stream to the local sshd front door if `ssh_listen = "socket"` is retained.

On the client, add a small `vole ssh-proxy` shim that opens TLS to port 443, sends the upgrade, and bridges stdin/stdout. Then:

- `client.SSHCommand` / `GitSSHCommand` add `-o ProxyCommand=vole ssh-proxy ...` when the remote is marked HTTPS or when configured for the instance.
- A `vole ssh-config` / setup step can write the same `Host` block for plain `git` and `ssh` users.
- Runner/job environments reuse the same proxy command; `GIT_SSH_COMMAND` already flows from `ci/agent`.

**Why this is attractive**

- **No auth changes.** The existing SSH handshake, `user_keys`, per-run credentials, command whitelist, ACL checks, audit records, LFS transfer, and runner protocol keep working exactly as they do now.
- **One credential path.** Removing an SSH key still revokes access immediately; run credentials keep their repo/run/expiry scoping.
- **Fast to land.** The server delta is a WebSocket/Upgrade handler and exposing the SSH connection entry point; the client delta is proxy-command generation plus accepting `https://` remotes in Vole's helpers.

**Caveats**

- Long-lived upgrades are sensitive to reverse proxies and load balancers: nginx needs `proxy_http_version 1.1`, `Upgrade`/`Connection` headers, `proxy_buffering off`, and long read/send timeouts. Some corporate proxies block WebSocket upgrades.
- Go's HTTP/2 server does not support `http.Hijacker`; the tunnel client should negotiate HTTP/1.1 with TLS ALPN (`http/1.1`) and proxies should forward the upgrade over HTTP/1.1. Supporting HTTP/2 would mean RFC 8441 extended CONNECT, which is much less universally supported.
- It is not a native HTTPS Git surface: a plain `git clone https://host/repo.git` still cannot push, and clients need either the proxy command or Vole's wrapper. It is an HTTPS-only network exposure, not an HTTP-native forge API.

---

## Option 2: Native HTTPS Git/LFS/API with SSH-key challenge-response

If “HTTPS only” means no SSH framing at all (for example a PaaS/CDN/WAF that only understands ordinary HTTPS), add first-class HTTPS writes and authenticate them using the existing SSH public keys without introducing passwords.

### Authentication design

Reuse the existing roster and run-credential tables rather than adding a password store:

1. The client proves possession of an SSH key by signing a short server challenge with the key (`ssh-agent` via `golang.org/x/crypto/ssh/agent`, or `ssh-keygen -Y sign` as a fallback).
2. The server looks up the fingerprint in `user_keys` (or `runs.RunCredential` for a job key), verifies the signature against the stored public key, checks the account is active, and mints a short-lived random HTTP token. Store only its hash in `instance.db`, like browser sessions and `sshsession` tokens, scoped to account, key fingerprint, repository if relevant, capability, and expiry.
3. Git and git-lfs use that token through the standard HTTP credential mechanism. A `git-credential-vole` helper performs the challenge/sign exchange and returns the short-lived token as the Basic-auth password (or as a Bearer token for API calls). For direct API requests, the same helper can sign per-request assertions including method, path, timestamp, nonce, and body hash.

Important details:

- **Do not store long-lived personal access tokens as the primary design.** They would add a second credential class that is not tied to SSH-key revocation and will end up in credential stores and logs. A short-lived, key-derived token keeps “the SSH key is the credential.”
- **Revocation stays immediate**: look up the key/run credential on each exchange (or use the roster snapshot), refuse retired accounts, and drop tokens bound to removed keys. Token TTL can be short because the helper can renew transparently.
- **Bots and CI** already have an ephemeral private key written into the job; the credential helper can sign with that key, preserving the same `VOLE_KEY_ID`/repo/run scoping that `ssh.exec` applies today.
- **Host verification** remains TLS certificate verification; the existing SSH host-key trust is only needed if we keep a tunnel or dual transport.

### Server endpoints needed

- **Git Smart HTTP write path**: extend `server/githttp` to accept `git-receive-pack`, stream large request bodies with proper caps/quotas/concurrency control, and run the same pre-/post-receive environment and ACL checks as `ssh.exec`. Also allow authenticated reads so private repositories can be cloned/fetched over HTTPS.
- **LFS HTTP upload/download/lock**: accept authenticated batch uploads, object PUTs, and locking API calls under `/<name>.git/info/lfs/` with the same role checks as `serveLFS`.
- **HTTP API for SSH verbs**: either move the `vole-*` command handlers onto HTTP routes (good long-term shape: `whoami`, roster, change merge/status, secrets, channels, admin, runs, workflow dispatch), or keep an HTTPS request/response RPC endpoint. The runner lease/heartbeat/log/finish stream can become long-poll + POST or a WebSocket stream; the current line-JSON protocol maps cleanly onto either.
- **Client changes**: accept `https://host/repo.git` in `client` and `ci/agent`, build HTTPS clone URLs in `RepoURL`, configure `credential.https://<host>.helper`, and keep `ssh://` working for compatibility.

### Trade-offs

This is the cleanest end state for proxies/CDNs and ordinary HTTPS clients, and it gives private repositories authenticated HTTPS reads as a bonus. The cost is substantial: a new authenticated push path must preserve all `server/hook` policy and quota behavior; LFS upload/lock parity is a separate body of work; every SSH-side API and the runner protocol need HTTP equivalents; and the credential helper must be installed and configured on developer machines and inside CI images. It also needs careful review of token replay, rate limiting, CSRF separation (API auth via headers, not browser cookies), and secret-endpoint auditing.

---

## Suggested direction

I would treat these as two milestones rather than either/or:

1. **Immediate: add an SSH-over-HTTPS WebSocket tunnel.** It makes an instance reachable with only TCP 443 open and preserves 100% of Vole's existing public-key auth, audit, LFS, and runner behavior with a comparatively small, low-risk change. Make it explicitly a transport shim, with clear proxy requirements and an option to disable the direct SSH listener. Update `vole ssh-config`/client setup to inject the proxy command, and teach `client` to accept HTTPS instance URLs while translating them to the tunnelled SSH target.
2. **Strategic: add native HTTPS Git push, LFS writes, and a key-signed HTTP auth exchange** in slices, starting with the challenge/token exchange and Git receive-pack, then LFS, then the CLI/runner APIs. Keep SSH as a supported transport during the transition so existing clones, runner hosts, and scripts do not break.

A shorter-term fallback worth considering only for unattended bots is an admin-issued token stored hashed in `instance.db`, but it weakens the “one public-key credential resolves to one account” model and needs its own revocation and audit story, so I would not make it the primary HTTPS mechanism.

Open questions before implementation: does “HTTPS only” target a port-443-only firewall (tunnel is sufficient), or does it require strict L7 HTTPS with no long-lived upgrade streams (native option 2)? Also whether the runner is allowed to keep a persistent WebSocket or needs stateless request/poll endpoints.
