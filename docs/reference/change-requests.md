# Change-request semantics

A change request connects a base branch, a proposed head, review records, and CI
results. This reference defines branch following, approval validity, combined
results, and stored files. For the normal review procedure, see
[Change requests](../change-requests.md).

## Storage layout

```text
changes/<ulid>/change.md
changes/<ulid>/comments/<ulid>.md
changes/<ulid>/approvals/<account-name>.md
```

`change.md` records the title, state, author, base, head, followed head ref, and
`closes:` issue ids. Discussion and approvals use the same metadata branch and
pre-receive validation as issues.

The author or a maintainer can correct the title and description without changing
the base or head. Those edits do not invalidate approvals, including on a closed
or merged record.

## Branch following and pinning

A request opened from a branch stores that branch in `head_ref:` and its current
remote tip in `head:`. After every accepted push to the followed branch, Vole
moves `head:` to the new tip. A normal push therefore needs no `change update`.

Vole resolves the branch on the remote. If the local clone is behind, the command
records the remote tip and reports that difference on stderr. A branch that exists
only locally can be recorded with a warning that it is not yet on the remote. Vole
refuses a head that is already the base or an ancestor of it.

A request opened from a bare commit has no followed branch and stays pinned to
that commit. For an open request:

- `vole change update <id> --head <branch>` follows a branch;
- `--head <commit>` pins one commit;
- `--base <branch>` changes the review's target and diff.

Deleting a followed branch leaves its last observed commit in `head:`, and the
request page reports that the branch is gone.

Contributors can propose only branches below
`refs/heads/contrib/<account>/`. Maintainers and admins can propose ordinary
shared branches. The browser and pre-receive hook apply the same restriction.

## Linked issues

`change.md` stores full issue ULIDs in `closes:`. `--closes` accepts an issue
number or ULID, resolves it when the request is written, and rejects a number
that names another change request. The issue must already exist.

Landing a merged request closes its linked issues in the same metadata commit.
Linking alone does not close an issue, and closing a request without landing it
leaves linked issues open. Only an open request can be relinked because a merged
request's list records what its merge did.

When `require-issues` is enabled, the browser and push gate reject new requests
with an empty list. Existing requests remain valid.

## Approval validity

An approval names the base branch and proposed head commit. Only the account
named by `approvals/<account-name>.md` can create, change, or remove that file.
The request's `author` blocks self-approval. An admin repair is recorded in the
audit log.

An approval counts only while:

- its account is active;
- the account currently has `maintainer` or `admin` on the repository;
- its head is still the request's head;
- its base is still the request's base.

Retiring an approver or reducing its role therefore stops the approval counting
without deleting its file. The page marks it **no longer counts**. Moving the
head or base invalidates the approval; moving only the base branch's current tip
does not, because the approval names the base branch rather than its old commit.

Browser approvals carry the base and head displayed by the form. Vole refuses an
approval submitted after either target moved, preventing an approver from
approving a diff they did not see.

## Approvals and combined results

A protected branch accepts the reviewed head directly when no other commit has
landed. If the base moved and cannot fast-forward, Vole builds the merge of the
current base and reviewed head, tests that combined tree, and lands the commit it
tested.

The combined result:

- uses workflow files from the merge tree, including changes from the base;
- runs when the head is pushed and again when the base moves for a request under
  review or waiting to merge;
- does not deploy the repository's site;
- uses the contributor's cache namespace and CI allow decision when derived from
  a contributor branch.

The base move does not invalidate the head approval, but the combined result must
pass. Once that same merge commit lands, ordinary branch jobs do not repeat work
that the combined run already performed. Site deployment still runs on the branch
because the combined result never publishes it.

A hand-created merge push is accepted only when its tree equals a clean merge of
the base tip and reviewed head and its combined checks passed. Extra content and
manual conflict resolutions are rejected because they were not reviewed under
that approval. Use `vole change merge` or the browser's merge action instead.

**Merge when ready** survives base movement. It stops when the head changes, the
request closes, the actor loses merge permission, or the branches conflict. Every
landing rechecks approval, permission, and combined-result state at the moment the
branch moves.

The request page reports these combined states:

- **Passed with the latest main** — the merge can land.
- **Testing the merge with the latest main** — merge can wait for the run.
- **The combined result failed** — inspect the named run and push a fix.
- **Conflicts with the latest main** — resolve the conflict on the head branch.

Vole also checks mergeability with Git without modifying a working copy. If the
needed commits or base are unavailable, it reports that the answer is unknown
rather than guessing.

A merged request retains `merged_base`, the base tip before landing, so its Files
tab can still show the diff after the head becomes part of the base.

## Queue statuses

The change list derives one status from the current head, approvals, checks, and
mergeability:

| Status | Meaning |
|---|---|
| **Waiting on CI approval** | A maintainer has not allowed this contributor tip to run. |
| **Waiting on CI jobs** | Checks are queued or running. |
| **CI failed** | A check ran and failed against this commit. |
| **CI could not run** | The runner could not start the job; rerun after fixing the machine. |
| **Waiting for review** | Fewer valid approvals exist than the base requires. |
| **Merge conflict** | The head no longer merges cleanly into the base. |
| **Ready to merge** | Required approvals and checks are satisfied. |
| **Merged** / **Closed** | The request landed or was closed without landing. |

The list sorts by the newest metadata commit in each request directory, including
edits, comments, and approvals.

## Review comments

A general comment belongs to the request discussion. A line comment also records
its path, line, old or new side, and source blob. The web interface shows it in
both Conversation and Files and marks it outdated when the file changes.

Conversation comments use `#c-<ulid>` anchors; line comments in Files use
`#inline-c-<ulid>`. A conversation excerpt reads the exact blob named by the
comment, so later edits do not change the reviewed context.

Comments support `reply_to`, one-level display nesting, editing, and deletion.
Only the author can edit or delete a comment; an admin override is audited.
Deletion leaves a tombstone for replies and does not erase Git history.

The CLI needs the relevant commits locally to create a line comment. Run
`git fetch` when it reports that they are missing.

## Protected branches

Protected-branch patterns are exact refs such as `refs/heads/main` or prefixes
ending in one `*`, such as `refs/heads/release/*`. Invalid patterns are rejected
rather than stored without effect.

`set-approvals` controls the number of valid approvals; `0` means admin-only.
`checks enable` additionally requires passing trusted CI results. Admins can push
protected branches directly. Merges through review and privileged overrides are
recorded in `data/audit.log`.
