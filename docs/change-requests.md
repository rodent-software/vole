# Change requests

Use a change request to review a branch before it lands. Vole stores the
request's base and head, discussion, approvals, and linked issues on the
repository's `vole` branch. CI results remain on the instance and appear beside
the review.

## Open a request

Start with a branch on the Vole remote. A maintainer can push an ordinary branch:

```sh
git switch -c fix-search
git push -u origin fix-search
```

A contributor must use their account namespace instead:

```sh
git push -u origin HEAD:refs/heads/contrib/<account>/fix-search
```

Open the request from a clone:

```sh
vole change new \
  --title "Handle an empty search index" \
  --base main \
  --head fix-search \
  --closes 42 \
  -m "Explain the cause, the fix, and how you tested it."
```

Use `--closes` only when an issue exists. Repeat it to link multiple issues, or
omit it when the repository does not require a link. The browser's **Open change
request** form lists branches your account may propose and provides the same
fields.

The request follows its remote head branch. If your clone is behind, Vole records
the remote tip rather than your stale local commit. A request must contain a
change: Vole refuses a head that is already the base or one of its ancestors.

## Review and discuss

Inspect the request and its checks:

```sh
vole change show 43
```

The output identifies the exact base and head, required approvals, CI runs, and
combined-result state when a merge is needed. In the browser, **Conversation**
contains the discussion and approvals, **Commits** lists the branch's commits
oldest first with a page for each, **Files** contains the diff and line comments,
and **Runs** contains workflow results.

Add general or line-specific feedback:

```sh
vole change comment 43 -m "Does this handle an empty repository?"
vole change comment 43 --path internal/search.go --line 88 \
  -m "This drops the empty-index check."
vole change comment 43 --reply-to <comment-id> -m "Added a regression test."
```

Use `--side old` to comment on a removed line. A line comment retains the blob it
was written against, so the review can show its original context after the branch
moves. The browser marks outdated line comments when the file changes.

## Address review

Commit on the same branch and push it:

```sh
git push origin fix-search
```

The request automatically follows the new remote tip. Do not run
`vole change update --head` after an ordinary push. A new head invalidates
approvals of the old head and needs new CI results. Contributor-branch CI also
waits for a maintainer to allow the new tip.

Use `change update --head <branch>` only to follow a different branch, or
`--head <commit>` to pin a request to one commit. Use `--base <branch>` when
retargeting the review; changing the base also requires fresh approval.

## Approve and merge

A reviewer with maintain access approves the exact displayed head:

```sh
vole change approve 43
```

Do not approve your own request. After the required approvals and checks pass, a
maintainer can land it:

```sh
vole change merge <request-ulid>
```

Use the full ULID printed by `change new` or `change show` for this server-side
operation. The browser's **Merge** action performs the same checks. If `main`
moved after the review, Vole tests the combined base and head before landing it.
**Merge when
ready** lands that combined result after it passes. A new head, a closed request,
lost merge permission, or a conflict cancels that wait.

See [Approvals and combined results](reference/change-requests.md#approvals-and-combined-results)
for the exact invalidation and merge rules.

## Correct the title or description

The title and description are prose, not what a review names: an approval names
its base and head. Fix either one without starting the review over, including on
a request that has already closed or merged:

```sh
vole change update 43 --title "Handle an empty search index"
vole change update 43 -m "Corrected explanation, same reviewed commit."
vole change update 43 -F notes.md
```

`--title` replaces the title; `-m` or `-F` replaces the description. Both leave
the base, the head, and any approval untouched.

## Link issues to a change

A change's `closes:` metadata, not prose such as `Fixes #42`, closes issues when
the change lands:

```sh
vole change update 43 --closes 42
vole change update 43 --closes 42 --closes 44
vole change update 43 --no-closes
```

Each update replaces the list. The flag accepts an issue number or ULID and
stores the full ULID. Linking does not close the issue immediately, and closing a
request without merging leaves its issues open. Only an open request's author or
a maintainer can change the list.

Instance admins can require at least one linked issue for new requests:

```sh
vole admin acl require-issues enable demo
```

Existing requests are unaffected when this policy changes.

## Stack dependent requests

Open the upper request against the lower branch to isolate its diff:

```sh
vole change new --title "Add ranking" \
  --base fix-search --head add-ranking -m "Depends on the empty-index fix."
```

After the lower request lands, retarget the upper request:

```sh
vole change update 44 --base main
```

Retargeting changes the diff and invalidates earlier approvals.

## Configure review policy

Instance admins manage protected branches and their requirements:

```sh
vole admin acl protect add demo refs/heads/main
vole admin acl set-approvals demo 2
vole admin acl checks enable demo
```

Admins can push protected branches directly; Vole records merges through review
in `data/audit.log`. Required checks count only results from accounts with the
`runner` role; maintainers and admins count implicitly. See
[Who can run jobs and report results](runner.md#who-can-run-jobs-and-report-results).

## Next

- [Change-request semantics](reference/change-requests.md) — branch following,
  approval validity, combined results, and queue statuses.
- [Workflows](workflows.md) — run the checks a protected branch requires.
- [CLI reference](cli.md#change-requests) — look up every change command and option.
