---
mermaid: true
---

# Change requests

Use a change request to review a branch before it lands. Vole records the exact
base and head under review, the discussion, and each approval on the
repository's `vole` branch. CI results remain on the instance and appear beside
the review.

<figure class="doc-figure">
  <div class="mermaid" data-source="flowchart TB; push[&quot;Push a branch&quot;] --&gt; open[&quot;Open a change request&quot;]; open --&gt; review[&quot;Review&lt;br/&gt;approve the displayed head&quot;]; review --&gt; checks[&quot;Checks pass&lt;br/&gt;required runner results&quot;]; checks --&gt; merge[&quot;Merge&lt;br/&gt;land and close issues&quot;]"></div>
  <figcaption>An approval names an exact base and head. Push a new commit and that head needs fresh approval and checks.</figcaption>
</figure>

<figure class="doc-figure">
  <a href="../assets/screenshots/change-review.webp" target="_blank" rel="noopener"><img src="../assets/screenshots/change-review.webp" alt="A merged Vole change request showing its description, review status, checks, changed files, and linked issues."></a>
  <figcaption>A merged change request in Vole's own repository: description and discussion, required checks, changed files, and linked issues.</figcaption>
</figure>

Start from a clone whose Vole remote is `origin`. The examples use a `fix-search`
branch, issue `#1`, and change request `#2`. Issues and requests share one number
sequence, so your request may have a different number.

## 1. Push a branch

Create a branch, commit your changes, and push it. Replace `<file>` with the
paths you changed:

```sh
git switch -c fix-search
git add <file>
git commit -m "Handle an empty search index"
git push -u origin fix-search
```

A maintainer can push an ordinary branch. A contributor must push into their
account namespace instead:

```sh
git push -u origin HEAD:refs/heads/contrib/<account>/fix-search
```

Use that full contributor branch name for `--head` below.

!!! note "Contributor branches and CI"
    CI waits for a maintainer to choose **Allow CI** for the exact contributor
    commit. Every new head needs another decision. See
    [Contributor branches](workflows.md#contributor-branches).

## 2. Open the request

Open a request from `fix-search` into `main`:

```sh
vole change new \
  --title "Handle an empty search index" \
  --base main \
  --head fix-search \
  --closes 1 \
  -m "Explain the cause, the fix, and how you tested it."
```

Omit `--closes 1` when there is no issue to close. Repeat it to link multiple
issues. The command prints the request's durable ULID and ends with:

```text
opened as #2
```

The browser's **Open change request** form offers the same fields and lists
branches your account may propose.

The request follows the remote head branch. If your local branch is behind, Vole
records the remote tip rather than your stale commit. The head must contain a
change: Vole refuses a head that is already the base or one of its ancestors.

## 3. Review and discuss

List open requests and inspect one:

```sh
vole change list
vole change show 2
```

`change show` prints the exact base and head, followed branch, approval state,
mergeability, and combined-result state when a merge is needed. It also prints
comment IDs for replies and edits.

In the browser, use **Conversation** for discussion and submitted reviews,
**Commits** for the branch history, **Files** for the diff and line comments,
and **Runs** for workflow results.

Add general feedback or comment in the discussion:

```sh
vole change comment 2 -m "Does this handle an empty repository?"
```

Discussion comments are not anchored and never count as review debt. Review work
is submitted as a review, which pins the reviewed head and groups inline review
comments in one atomic write:

```sh
vole change review 2 --state changes_requested -m "Please address the line notes."
vole change review 2 --state changes_requested -F review.json
```

The states are `commented` (the default), `changes_requested`, `approved`, and
`dismissed`. A review records the base and head it reviewed. For each reviewer,
their latest decision on the current target determines the result:

- `approved` records that reviewer's approval when they are an eligible
  non-author approver; it counts toward the merge requirement.
- `changes_requested` removes that reviewer's approval and blocks landing on the
  current target until they later approve or dismiss their decision, or the
  target moves.
- `dismissed` withdraws that reviewer's approval and clears their requested
  changes.
- `commented` is neutral: it leaves any existing approval or requested-changes
  decision alone.

To submit summary text in a file or JSON review payload:

```json
{
  "state": "changes_requested",
  "summary": "Reviewed the retry path; one issue below.",
  "comments": [
    {
      "body": "This drops the empty-index check.",
      "path": "search.go",
      "line": 42,
      "side": "new"
    }
  ]
}
```

Everything is validated against the metadata tree and applied in one metadata
commit. A rejected item rejects the whole review without a partial update.

Reply to a review thread and resolve or reopen it:

```sh
vole change review reply 2 <comment-id> -m "Added a regression test."
vole change resolve 2 <comment-id>
vole change unresolve 2 <comment-id>
vole change threads 2 --format json
```

A review comment retains the source blob it reviewed and the head it was written
against, so Vole can show its original context, mark its anchor outdated when
that file changes, and show which earlier revision a thread belongs to. Deleted
comments leave tombstones; their old text remains in Git history.

## 4. Address review

Commit on the same branch and push again:

```sh
git push origin fix-search
```

The request follows the new remote tip automatically. Do not run
`vole change update --head` after an ordinary push. A new head makes approvals
of the old head stop counting and needs new CI results. Contributor-branch CI
also waits for approval of the new tip.

Use `change update --head <branch>` only to follow a different branch, or
`--head <commit>` to pin the request to one commit. Use `--base <branch>` to
retarget the review; changing the base also invalidates earlier approvals.

## 5. Approve and merge

A reviewer other than the author, with maintainer or admin access, approves the
exact displayed base and head by submitting a review with state `approved`:

```sh
vole change review 2 --state approved -m "Looks good."
```

The approval is written in the same metadata commit as the review. Vole refuses
self-approval. To withdraw an approval without asking for changes, submit a
`dismissed` review:

```sh
vole change review 2 --state dismissed -m "Withdrawing approval."
```

In the browser, choose **Approved**, **Request changes**, or **Commented** in the
review form. After you approve, the page offers **Withdraw approval**.

After the required approvals, no active changes-requested decision, and trusted
CI checks pass, a maintainer can merge the request:

```sh
vole change merge 2
```

The number printed by `change new` or `change show` works for this server-side
operation; use the full ULID when the reference must survive rewritten metadata
history. The browser's **Merge** action applies the same rules.

If the base moved and the branches cannot fast-forward, Vole tests the combined
result before landing it. When that result is still running, the merge command
or **Merge when ready** waits to land a passing result. A new head, a closed
request, lost merge permission, or a conflict cancels the wait.

After merging, update your local base branch and inspect the result:

```sh
git switch main
git pull
vole change show 2
vole issue show 1
```

The request is now `merged`. A linked issue is `closed`; omit the issue command
if the request did not link one.

## Correct the title or description

Correct prose without starting the review over, including on a closed or merged
request:

```sh
vole change update 2 --title "Handle an empty search index safely"
vole change update 2 -m "Corrected explanation; the reviewed head is unchanged."
```

`--title` replaces the title; `-m` or `-F` replaces the description. These edits
leave the base, head, and approvals untouched because approvals name commits,
not prose.

## Attach files to a change

Use `--attach <file>` with `change new`, `change update`, or `change comment`, or
`vole change attach <id> <file>...`. In Markdown, link the file relative to the
request or comment with an `attachments/` path such as `attachments/run.log`.
The browser forms offer the same upload control and list each file with a
download link.

## Link issues to a change

The request's `closes:` metadata, not prose such as `Fixes #1`, closes issues
when the change lands:

```sh
vole change update 2 --closes 1
vole change update 2 --closes 1 --closes 3
vole change update 2 --no-closes
```

Each update replaces the complete list. `--closes` accepts an issue number or
ULID and stores the full ULID. Linking does not close an issue immediately, and
closing a request without merging leaves its issues open. Only an open request's
author or a maintainer can change the list.

Instance admins can require at least one linked issue for new requests:

```sh
vole admin acl require-issues enable demo
```

Existing requests are unaffected when this policy changes.

## Close a request without merging

Close a request you do not intend to land, or reopen it to continue:

```sh
vole change close 2
vole change reopen 2
```

Closing without merging leaves linked issues open and does not move the base
branch.

## Stack dependent requests

With both branches pushed, open the upper request against the lower branch to
isolate its diff:

```sh
vole change new --title "Add ranking" \
  --base fix-search --head add-ranking \
  -m "Depends on the empty-index fix."
```

After the lower request lands, retarget the upper request:

```sh
vole change update 3 --base main
```

Retargeting changes the diff and invalidates earlier approvals.

## Configure review policy

Instance admins can protect branches and require approvals and CI:

```sh
vole admin acl protect add demo refs/heads/main
vole admin acl set-approvals demo 1
vole admin acl checks enable demo
```

For sensitive paths, add path-scoped merge rules that apply on top of the normal
approval count when a protected-branch landing changes matching files:

```sh
vole admin acl path add demo '.vole/workflows/** approvals=2 role=maintainer human'
vole admin acl path add demo '.vole/jobs/** approvals=2 role=maintainer human'
vole admin acl path add demo '.vole/images/** approvals=1 role=maintainer human'
```

Every matching rule must be satisfied; the rule, its approver role, named
approvers, and human-only requirement are explained in
[Path-scoped merge rules](accounts-and-access.md#path-scoped-merge-rules).
Matching rules and progress appear in the request's Approvals section and in
`change show`, and the change list marks a change that still needs path
approvals as **Waiting for path review**.

Admins can push protected branches directly. Merges through review and privileged
overrides are recorded in `data/audit.log`. Required checks count only results
from accounts with the `runner` role; maintainers and admins count implicitly.
See [Who can run jobs and report results](runner.md#who-can-run-jobs-and-report-results).

## Change-request semantics

A change request connects a base branch, a proposed head, review records, and CI
results. This section defines the storage and validation rules behind the
workflow above.

### Storage layout

```text
changes/<ulid>/change.md
changes/<ulid>/comments/<ulid>.md
changes/<ulid>/reviews/<ulid>.md
changes/<ulid>/reviews/<ulid>/comments/<ulid>.md
changes/<ulid>/threads/<root-comment-ulid>.md
changes/<ulid>/approvals/<account-name>.md
changes/<ulid>/drafts/<account-name>/draft.md
changes/<ulid>/drafts/<account-name>/comments/<ulid>.md
changes/<ulid>/drafts/<account-name>/comments/<ulid>/attachments/<path>
```

`change.md` records the title, state, author, base, head, followed head ref, and
`closes:` issue IDs. Reviews record the author, state, reviewed base and head,
creation time, and summary. Discussion, reviews, and approvals use the same
metadata branch and pre-receive validation as issues. Approvals are the current
merge-gate records written atomically from approved reviews. CI records remain in
`data/instance.db`.

### Branch following and pinning

A request opened from a branch stores that branch in `head_ref:` and its current
remote tip in `head:`. After every accepted push to the followed branch, Vole
moves `head:` to the new tip.

Vole resolves the branch on the remote. If the local clone is behind, the command
records the remote tip and reports that difference on stderr. A branch that exists
only locally can be recorded with a warning that it is not yet on the remote.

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

### Linked issues

`change.md` stores full issue ULIDs in `closes:`. `--closes` resolves each issue
when the request is written and rejects a number that names another change
request.

Landing a merged request closes its linked issues in the same metadata commit.
Only an open request can be relinked because a merged request's list records what
its merge did. When `require-issues` is enabled, the browser and push gate reject
new requests with an empty list; existing requests remain valid.

### Approval validity

An approval names the base branch and proposed head commit. It comes from a
submitted review with state `approved`, from an account that is not the request
author; only the account named by `approvals/<account-name>.md` can create,
change, or remove that file. The request's author cannot approve their own
request. A later `changes_requested` or `dismissed` review from the same reviewer
removes their approval; a `commented` review leaves it alone. An admin repair is
recorded in the audit log.

An approval counts only while:

- its account is active;
- the account currently has `maintainer` or `admin` on the repository;
- its head is still the request's head;
- its base is still the request's base.

Retiring an approver or reducing its role therefore stops the approval counting
without deleting its file. The page marks it **no longer counts**. Moving the
head or base invalidates the approval; moving only the base branch's current tip
does not, because the approval names the base branch rather than its old commit.

Review submissions carry the base and head displayed by the form. Vole refuses
a review or approval submitted after either target moved, preventing an approver
from approving a diff they did not see.

### Review decisions and threads

Each reviewer's latest `approved`, `changes_requested`, or `dismissed` review on
the current base and head is their active decision; `commented` reviews are
neutral. An active `changes_requested` decision blocks landing on that target
independently of the review-thread setting. Unlike approvals, it does not depend
on an approval count: any reviewer who may discuss the repository can request
changes and must later approve, dismiss, or leave the target behind for the
block to clear. Top-level review comments from a `changes_requested` review are
actionable review threads; comments from `commented` or `approved` reviews are
informational and do not become review debt.

A `changes_requested` review with no inline comments carries its summary as an
unanchored review thread, so it is visible as an unresolved thread and can be
resolved or reopened like any other review comment. A later approval or
dismissal from the same reviewer on the same target resolves that synthetic
thread; explicit resolutions still take precedence.

### Approvals and combined results

A protected branch accepts the reviewed head directly when it can fast-forward.
If the base moved and cannot fast-forward, Vole builds the merge of the current
base and reviewed head, tests that combined tree, and lands the commit it tested.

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

Every landing rechecks approval, permission, and combined-result state when the
branch moves. The request page reports these combined states:

- **Passed with the latest main** — the merge can land.
- **Testing the merge with the latest main** — merge can wait for the run.
- **The combined result failed** — inspect the named run and push a fix. A failed
  combined result also fires `on.workflow-run` triggers that ask for `failed`, with
  the change request, base, reviewed head, candidate ref/commit, and producer run
  id in the event payload, so a repair workflow can inspect the failure and decide
  whether to update the head branch.
- **Conflicts with the latest main** — resolve the conflict on the head branch.

Vole checks mergeability with Git without modifying a working copy. If the needed
commits or base are unavailable, it reports that the answer is unknown rather
than guessing. A merged request retains `merged_base`, the base tip before
landing, so its Files tab can still show the reviewed diff.

### Queue statuses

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

### Review comments

Discussion comments are ordinary conversation and have no line anchor or
resolution state. Review work is submitted as a review with a state, summary,
and inline review comments; each review is pinned to the head it reviewed.

In the web interface, review work is kept in a server-side draft for the account
on the request, so it survives reloads, tab changes, and another browser session.
The **Submit review** form is a modal opened from the change's top actions on
Conversation, Files, Commits, and Runs; without JavaScript it falls back to an
inline panel linked from that action. It shows the base and head being reviewed,
the staged comment count, the saved summary and decision, and attachment
previews. Staging an inline comment or uploading an attachment on the Files tab
adds it to the draft even without JavaScript; **Save draft** persists the
summary and decision, and **Submit review** writes the whole draft as one review.
If the base or head moves while a draft is open, the modal warns that the draft
targets an older target, disables submission, and offers an explicit move to the
current target or discard. A submitted review removes the draft in the same
metadata commit. Conversation shows each submitted review as one card with its
inline threads grouped underneath; the Files tab renders the same comments
beneath their diff lines. A comment is marked as an older revision or outdated
anchor when the request head or file moved on.

A top-level comment submitted with a `changes_requested` review is an
actionable review thread and has a resolution record in
`threads/<root-comment-ulid>.md` with the state (`open` or `resolved`), account,
head, and time. Comments submitted with `commented` or `approved` reviews remain
informational threads without resolution state, so reviewers can leave notes
without opening blocking findings. Any account that may discuss may resolve or
reopen a review thread. When `require-review-threads` is enabled (the default),
every open review thread blocks a merge under the repository gate; disabling it
stops thread state from blocking, but an active `changes_requested` review
decision still blocks.

Review threads remain resolvable after a request is merged or closed so old
review debt can be cleaned up against the frozen head. Review comments use
`#c-<ulid>` anchors in Conversation and `#inline-c-<ulid>` in Files. A
conversation excerpt reads the exact blob named by the comment, so later edits
do not change the reviewed context.

Comments and review threads support replies, one-level display nesting, editing,
and deletion. A submitted review's summary can be edited in place from its card
on the Conversation tab, without changing its decision or reviewed target. Only
the author can edit or delete a comment or edit a review summary; an admin
override is audited. Deletion leaves a tombstone for replies and does not erase
Git history; deleting a review comment also removes its resolution record and
attachments.

### Protected branches

Protected-branch patterns are exact refs such as `refs/heads/main` or prefixes
ending in one `*`, such as `refs/heads/release/*`. Invalid patterns are rejected
rather than stored without effect.

`set-approvals` controls the number of valid approvals; `0` means admin-only.
`checks enable` additionally requires passing trusted CI results. An active
`changes_requested` review blocks landing regardless of the approval count or
thread setting. `require-review-threads disable` turns off the default merge gate
that refuses a landing while any review thread from a `changes_requested` review
is open; `require-review-threads enable` restores it. Admins can push protected branches directly. Merges through
review and privileged overrides are recorded in `data/audit.log`.

## Next

- [Workflows](workflows.md) — run the checks a protected branch requires.
- [Issues](issues.md) — link the work a request closes.
- [CLI reference](cli.md#change-requests) — look up every change command and
  option.
