---
author: keenan
created: 2026-10-29T18:34:00Z
reply_to: ""
---
## Plan: automatic combined testing + merge when ready (A2-lite, plus C)

This supersedes the issue's "C now, A1 as the minimum" recommendation. Under the
constraint that neither the author nor a reviewer should have to take an extra
step, A1 is not sufficient: it asks somebody to press **Test merge**, and to
press it again after the base moves ("stale, test again"). The same constraint
rules out D (rebase + re-approval churn) and E (still rebases). The useful shape
is A, delivered as A2 but without the parts of a landing queue that only matter
at high traffic.

The invariant is unchanged: **the commit that lands is the commit that was
tested**, and **a base move retests automatically without touching approvals**.

### What people have to do

- **Author:** push the branch as usual. A base move never asks for a rebase.
  Only a real conflict does, because the server must not invent a resolution.
- **Reviewer:** approve once. The approval names the head, not the base tip, so
  it survives base moves.
- **Merger:** one **Merge** click. If the combined result is green it lands; if
  it is still running, that same click arms it to land when green. No second
  click.
- **Operator:** nothing new. Candidate builds use the existing queue and runner
  pool.

### When the combined result is built

This is the part revised after discussion. Approval is not what makes the
combined result meaningful; it is only what makes landing possible. Testing
earlier is review information, not speculation.

- **On head push (debounced):** always build and test the candidate for any open
  request whose head is runnable. This is bounded by author activity, gives
  early integration feedback, and usually makes the result green before review
  finishes. A short quiet period (e.g. 2 minutes without another push) keeps a
  WIP burst from queueing a run per commit.
- **On base move:** retest requests that are approved, armed, or viewed
  recently. This bounds the cost to requests somebody is actually working on,
  instead of `open requests × merges`.
- **On approval, Allow CI, or Merge click:** kick the reconciler immediately.
  Usually a no-op, because the result is already there.
- **Dedupe by the candidate tuple.** The ref name carries the base tip and the
  head, so publishing the same tuple twice costs nothing and two readers reuse
  the first writer's commit.

A candidate derived from a contributor head still waits for the existing Allow
CI decision for that exact head. That is not a new step: the head run needs it
anyway, and the candidate derives its permission from the same record.

"Always" cannot guarantee the result is ready the instant an approval arrives:
a base move between the green run and the approval invalidates it. Guaranteeing
that would mean retesting every open request on every base move, which is the
unbounded cost. Merge-when-ready makes that wait invisible, so no second action
is required either way.

### Making the candidate exist and be testable

- **One identity.** `C = commit(MergeTree(baseTip, head))` with parents
  `[baseTip, head]`, published at
  `refs/vole/candidates/<request-id>/<baseTip>-<head>`. The ref name is the
  identity, so nobody has to recompute a commit hash. Creation is create-only:
  the first writer wins, later readers reuse its commit.
- **Why a ref is required.** The runner fetches `origin <sha>` and an
  unreferenced commit is not fetchable. Publishing the ref makes its tip a
  fetchable want; verified against a real repository with no
  `uploadpack.*` config change. The ref is outside `refs/heads/*` and
  `refs/tags/*`, so it cannot be pushed and does not appear in branch listings.
- **Queue it.** Enqueue the workflows at `C` (so base-side workflow changes
  apply) with `Branch = req.Base`, so `on.push.branches` filters and the gate
  see the landing branch.
- **Lookup vs publish.** The pre-receive hook gets a read-only lookup: it finds
  the ref by tuple, verifies parents and tree, and checks its runs. It never
  writes during pre-receive. The server's reconciler and `Prepare` own
  publishing.

### The gate

- If the new tip is a merge of the current base tip and the approved head, the
  tested SHA is the candidate, not `m.Request.Head`. `CheckGaps(C, base)` reads
  workflows at `C`, so a workflow change on the base applies to the landing.
- A fast-forward keeps today's path: `C == head`, no duplicate run.
- `Land` re-runs the full gate at the moment it moves the ref, so an armed
  merge still rechecks approvals, permissions, and base freshness.

### Close the pushed-merge hole (C)

In `FindApprovedMatch`, a pushed two-parent commit must also have the tree of
`MergeTree(oldTip, head)`. A merge carrying extra or different content is
refused, naming the mismatch. If the tree matches, the gate checks the candidate
results for that tree, so a hand-made merge rides the tested candidate instead
of needing its own untested SHA. A human-resolved merge is a new head and is
re-approved and re-tested; the server never resolves conflicts.

### Trust and side effects

Three traps to close while doing this:

- **Cache namespace.** The runner keys its cache namespace off the run's ref; a
  candidate ref would otherwise use the trusted `direct` cache. Pin a `trust`
  value at enqueue (`direct`, or `contrib-<name>` for a head from a contributor
  branch) and have `cacheFor` use it.
- **Contributor provenance.** A candidate must never be the first execution of
  a contributor commit. Require the exact head tip's allow record, derive the
  candidate's permission from it, and record both the head and the derived
  candidate.
- **No deploys from candidates.** Clear `PagesPath` at enqueue for candidate
  runs; the runner's branch-tip check would otherwise fail every candidate build
  of a pages job. Candidate runs are branch runs, not tag runs, so they publish
  no release.

`ForSHA` must include candidate refs alongside `refs/heads/*` (and must keep
excluding tag runs, so a release build cannot satisfy a branch check).

### Lifecycle

- Delete candidate refs for a request when the tuple changes (once their runs
  are terminal) and on merge/close.
- Older candidate runs are cancelled or left to finish; they no longer match a
  tuple and cannot satisfy the gate.
- Deleting the ref is what makes the commit eligible for a future git GC. There
  is no server-side git GC today, so objects linger harmlessly until an operator
  runs one.

### Merge when ready

Store a small intent `(repo, request, actor)` in the queue database.

- Merge click: green lands now; testing arms; failed or conflicted refuses and
  names the reason.
- The worker attempts `Land` on each new candidate result and re-runs the whole
  gate.
- The intent survives base moves (it is dropped when the head changes, the
  request closes, it conflicts, approvals are lost, or the actor loses merge
  permission).
- `vole change merge` behaves the same as the button, so the CLI and the page
  agree.

### UI, CLI, docs

- One new **Combined result** block: testing with the latest main, passed,
  failed (linked to the run), latest main moved and retesting, conflict on the
  branch, and "merging when the checks pass — cancel".
- The Merge control asks the same `Prepare` the write uses, and polls while a
  candidate is running or an intent is armed.
- `vole change show` prints the same status.
- Interface copy says "combined result" and "latest main", not "candidate",
  "base branch", or "head".
- Update `docs/change-requests.md` (remove "merge, then push" as the
  recommendation), `docs/workflows.md` and `docs/runner.md` ("what runs"), and
  `docs/cli.md` (`change merge` when-ready).

### Costs

- Base moves cost one full run per approved/armed/active request; head pushes
  cost one per request that has actually pushed. If that becomes the
  bottleneck, B (a merge train) is the next step, not a reason to test less.
- New state: candidate refs plus the auto-merge intent table and its cleanup.
- Conflicts remain a human decision.

### Order of work

1. **C only** — tree equality in `FindApprovedMatch`. Small, independent,
   closes a security-relevant hole.
2. **Candidate core** — publish/lookup the ref, `ForSHA` includes candidate
   runs, the gate checks `C`, fast-forward unchanged.
3. **Triggering and testing** — the reconciler and enqueue path with the
   revised trigger set, the trust/cache/no-deploy rules, and contributor
   derivation.
4. **Merge when ready** — intent table, worker, CLI/web parity.
5. **UI, docs, tests** — the states above; tests for candidate matching, tree
   verification, base-move invalidation, contributor policy, trigger debounce,
   and ref cleanup.

The first item is worth landing on its own even if the rest slips.
