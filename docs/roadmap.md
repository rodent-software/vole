# Vole — Implementation Roadmap

Phased plan for building the forge described in [the README](../README.md).

## Scope

**Single-tenant, self-hosted.** One Vole instance serves one team on one box. There is no
multi-tenancy, no hosted SaaS posture, and no organization/team hierarchy beyond a flat
list of users and repos.

**No federation.** Instances do not talk to each other. Read the README's "replicated
issues" bullet literally instead: because issues, change requests, and ACLs live in git
objects on sidecar refs, **every clone of a repo carries the full forge state**. Replication
is `git fetch`, not a protocol. State survives deleting the instance entirely.

These two constraints are what keep the project small enough to finish. They are assumed
throughout; see [Non-goals](#non-goals) for what they rule out.

## Architectural decisions

| Decision | Choice | Why |
|---|---|---|
| State model | Git is authoritative; SQLite is a derived read model | Rebuildable index means storage is a swappable detail |
| Git integration | Shell out to the `git` binary | Hooks, CAS ref updates, and full `receive-pack` semantics for free; go-git lacks all three |
| Transport | Smart HTTP via `git http-backend` | Battle-tested; SSH transport deferred |
| Metadata storage | Sharded sidecar refs (`refs/vole/issues/<shard>`, `refs/vole/crs`, `refs/vole/acl`) | Parallel writers, no single-ref contention, still fetchable as one glob |
| Metadata writes | Compare-and-swap ref updates, retry on loss | No lock server, no lost updates |
| ACL enforcement | `pre-receive` hook, mirrored in web handlers | Web-only gating makes `git push` the bypass |
| Binary layout | One static CGO-free binary, three modes (`serve`, `runner`, `hook`) | Drop-anywhere deployment |
| Index store | SQLite via `modernc.org/sqlite` | CGO-free; rebuildable, so swapping engines later is cheap |
| Config | TOML on disk, no database-backed settings | One box, one file, greppable |

## Non-goals

Explicitly **not** built. Each is additive later; none is load-bearing for the concept.

- Multi-tenant isolation, orgs, nested teams, per-tenant resource quotas
- Federation, peer replication, cross-instance search, global entity IDs
- SSH transport (HTTP + PATs first; SSH keys are Phase 7 work if demanded)
- Container-isolated CI steps (shell steps only in v1)
- Horizontal scaling, HA, multi-writer Postgres
- Kubernetes deployment story

## Phases

Each phase ends with something runnable and a measurement that proves it, not a checklist
of merged PRs.

### Phase 0 — Spikes and decisions (~1 week)

Throwaway code. Nothing merges. The point is to kill bad assumptions while they're cheap.

**Spike A — metadata write path.** Drive `git update-ref --stdin` from N concurrent Go
writers committing to a metadata tree. Measure commits/sec and CAS-retry rate with (a) a
single unsharded ref and (b) 256 hash-sharded refs. Also measure batched commits (coalescing
N entity writes into one commit) against per-entity commits.

**Spike B — smart HTTP through Go.** Proxy `git http-backend` as a subprocess, set the CGI
env correctly, run a 1 GB push, a `pre-receive` rejection, and a client abort mid-transfer.
Confirm hook stderr reaches the client and no orphaned `receive-pack` processes survive.

**Spike C — serving files from git trees.** Render a 10k-file tree as static pages with a
read-through cache. Record p50/p99 and memory for cold and warm cache.

**Exit criteria:** commits/sec at the 95th percentile under 32 writers with retry rate
recorded; a 1 GB push succeeds and a rejected push reports a real reason to the client;
p99 for a warm static file served from a 10k-file tree. Decisions written into the
[decision log](#decision-log).

### Phase 1 — It's a git server

The unglamorous foundation. If this phase isn't solid, nothing above it is trustworthy.

- Bare-repo store on disk with a stable repo identity; create/rename/delete via CLI and web
- Smart HTTP read and write, auth via HTTP basic + personal access tokens
- Users, sessions, PATs (hashed at rest, scoped, revocable)
- ACL v1: owner / write / read, stored on `refs/vole/acl`
- `pre-receive` + `update` hooks enforcing ACLs, protected branches, and object size limits
- Web UI: repo list, tree/blob browser, raw view, commit log
- Instance signing key generated at first boot and persisted (used from Phase 7)
- `vole index rebuild` implemented early and exercised by tests, even though the index has
  little to hold yet

**Exit criteria:** authenticated clone/push/fetch works against a fresh instance; an
unauthorized push is rejected by the hook with an actionable message; `vole index rebuild`
reproduces state after deleting the index file; a rejected push leaves no partial ref update.

### Phase 2 — Metadata layer and issues

The phase where the core bet is either proven or abandoned.

- Metadata tree schema: file-per-entity, sharded directories, stable IDs generated as
  monotonic counters committed alongside the entities
- CAS commit helper shared by all metadata writers, with retry and a bounded write queue
- Derived index with incremental update on ref change and full rebuild; every query path
  works from a cold index
- Issues: create, comment, edit, close/reopen, labels, assignees, cross-references
  (`#12`), full-text search over the index
- Markdown rendering with HTML sanitization
- Notifications: in-app first, email via SMTP config second

**Exit criteria:** deleting the SQLite file and running `vole index rebuild` reproduces
every issue byte-for-byte (diffed, not eyeballed); 32 concurrent commenters lose zero
comments; `git fetch 'refs/vole/*:refs/vole/*'` on a fresh clone yields a browsable issue
history with `git log`.

### Phase 3 — Change requests

- CR entity on `refs/vole/crs` referencing base branch + head branch + head SHA
- Diff view (three-dot against merge base), file tree, per-file collapse for large diffs
- Line-anchored review comments that survive force-pushes via `(path, blob-sha, line)` anchoring
- Review states: comment / approve / request changes
- Merge as a CAS update of the base ref from the reviewed head SHA; reject stale merges
  rather than clobbering
- Protected branches: required approvals, required status checks (wired in Phase 4)
- Conflict detection surfaced before merge is attempted

**Exit criteria:** a full CR flow on a real repo with review comments that stay attached
across a force-push; a merge raced by a concurrent push is rejected, not applied; a
protected branch cannot be pushed by a non-owner even with a valid token.

### Phase 4 — CI/CD

- `.vole/workflows/*.yaml` parsed and validated at push time; invalid workflows fail loudly
  on the CR rather than silently doing nothing
- Push-event queue persisted in SQLite, with at-least-once delivery
- Runner protocol: `vole runner` registers, long-polls for work, leases a job, heartbeats;
  an expired lease requeues the job
- Job execution: checkout by exact SHA from the server, sequential shell steps, per-step
  timeout, streaming logs
- Run records pin SHA + workflow file hash + toolchain env; signed with the instance key
- Statuses surfaced on CRs and satisfying required-check gating from Phase 3
- Log and artifact storage onto the content-addressed store (shared with Phase 5)

**Exit criteria:** a push runs a pipeline end-to-end; killing a runner mid-job results in
the job being requeued and completing on another runner; a run record can be verified
against the SHA it claims; a workflow that mutates its own definition mid-run still executes
the version it was queued with.

### Phase 5 — LFS

- `POST /objects/batch` implementing `application/vnd.git-lfs+json`, upload and download
- Content-addressed object store with size limits and reference counting
- Server-side pointer hygiene: warn on committed binaries above a threshold, provide a
  suggested `git lfs track` command in the rejection message
- `pre-receive` rejects LFS pointers whose objects are missing, before the ref moves
- Migrate CI artifacts onto the same store with the same GC story

**Exit criteria:** clone of an LFS repo pulls real objects through the proxy; a pointer
pushed without its object is rejected at hook time; GC never collects an object reachable
from a live ref.

### Phase 6 — Site hosting

- A designated pages ref per repo, served as static files directly from the git tree
- Per-repo hostname (`<repo>.<instance-domain>`) plus optional custom domain
- Automatic TLS via ACME when a domain is configured, with DNS-01 for wildcards
- ETag/`Last-Modified` from blob SHAs; correct `Content-Type` from extension and content sniff
- Cache invalidation on push to the pages ref, without a full rebuild

**Exit criteria:** a pushed doc tree is live in under 5 seconds; conditional requests return
`304`; a custom domain gets a certificate with no manual steps; serving a repo with a
path-traversal-shaped filename is safe.

### Phase 7 — Signing and audit

Scope is provenance and tamper-evidence for a single instance — no peer trust, no federation.

- User ed25519 key upload; commit signature verification with a visible verified/unverified badge
- All metadata commits signed with the instance key; verification of instance-signed
  metadata on read so a hand-edited ref is flagged
- Append-only instance audit log (auth events, key changes, ACL changes, repo deletion)
  as a hash chain in a dedicated ref, signed
- `git verify-commit` interop: signatures produced must verify with stock git tooling

**Exit criteria:** a commit signed by a registered key shows verified; a metadata commit
altered out-of-band is flagged on read; the audit chain detects a deleted middle entry;
signatures verify with `git verify-commit` outside Vole.

### Phase 8 — Operate it

- Metrics and traces (job queue depth, CAS retry rate, push latency, index lag)
- Backup and restore: documented artifact set, plus a restore drill in CI
- Quotas: per-repo size, object count, LFS bytes
- Metadata GC that never breaks history: entities are tombstoned, not dropped
- Upgrade path with an explicit schema-version step and a downgrade refusal that explains itself
- Multi-arch container images and a `vole init` flow that produces a working instance in
  one command
- Operator docs: TLS, SMTP, runner registration, backup cadence

**Exit criteria:** restore-from-backup drill passes in CI; upgrade N→N+1 succeeds on a repo
with live LFS objects and completes with no downtime; `vole init` produces a working
instance with one command on a clean box.

## Risks

**Metadata writes are ref CAS on a shared ref.** The whole state model rides on
`git update-ref` throughput, which is roughly hundreds of writes/sec per ref before retry
storms. Mitigations, in order of preference: shard refs (Spike A measures the gain),
coalesce writes into batched commits, and only then consider a write-ahead log in front of
the ref. This is settled in Phase 0, *before* the schema is built around per-entity commits.

**Derived index can silently drift from refs.** Any path that writes refs without updating
the index is a bug that shows up as missing data. Mitigation: the index is never written
except through one function that is given the ref transaction it is updating; a scheduled
`rebuild` diff against incremental state runs in CI.

**Hook-enforced policy can be bypassed by server-side operations.** Merges and other
server-initiated ref updates must route through the same validation as `pre-receive`, or
the ACL model has two implementations that will disagree. Mitigation: one policy function,
called from both, with a shared test fixture table.

**Diffs and file serving get expensive at scale before anything else does.** Static serving
straight from a tree is elegant and fast until it isn't. Spike C exists to find the cliff
before Phase 6 discovers it.

## Decision log

Filled in as phases land. Append; don't rewrite.

| Date | Decision | Rationale |
|---|---|---|
| — | Single-tenant, no federation | Keeps scope finite; removes global IDs, peer protocol, and multi-writer storage |
| — | Git authoritative, SQLite derived | Rebuildability makes the storage choice reversible |

## Open questions

- Workflow YAML dialect: own minimal schema, or a subset of GitHub Actions for familiarity?
  Leaning own schema — a subset that silently differs from the real thing is worse than a
  clearly separate one.
- Whether Phase 1 ships SSH transport early because operators expect it, despite HTTP
  being sufficient. Defer until someone actually complains.
- Email deliverability: rely on operator SMTP, or bundle a fallback? Leaning operator SMTP
  only, with a loud warning when unconfigured.
