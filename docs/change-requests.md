# Change requests

Review should not depend on a web session or a vendor. In Vole, a change request
is a normal branch and a normal push. Vole ties each approval to an exact commit,
so if the branch changes after approval, the approval no longer applies.

## Files behind a request

```text
requests/<ulid>/request.md                 # title, state, author, base, head
requests/<ulid>/comments/<ulid>.md         # discussion
requests/<ulid>/approvals/<account-id>.md  # one approval per account
```

## Opening and landing a request

A contributor opens a request from the web after pushing a branch under
`refs/heads/contrib/<name>/`. The **Open change request** form on the
repository's change-request page lists their namespaced branches; the browser
builds the request from the branch's current commit. A contributor cannot name an
arbitrary commit or another account's branch. The namespace is the account name,
which is fixed at creation, so changing a display name never moves a branch. CI
for that commit is held until a maintainer allows the exact tip from the
repository page.

Maintainers can still use the CLI:

```sh
# The author pushes a branch and opens a request.
git push origin feature:refs/heads/feature
vole change new --title "Retry on timeout" --base main --head feature -m "Rationale."

# An approver reviews that commit and approves it.
vole change approve <id> --as <your-name>

# The author lands it. Vole checks that the approval still matches the new tip.
git push origin feature:refs/heads/main
```

Other commands:

```sh
vole change list [--state open|closed]
vole change show <id>
vole change update <id> --head <rev>
vole change close <id>
vole change reopen <id>
```

`vole change show <id>` also tells you whether the branch still merges, when the
needed commits are available locally. If they are not, it says so rather than
guessing.

## How approvals work

A protected branch only accepts an update if the new tip is the approved commit,
or a merge of that commit with the current branch. That is why "merge, then push"
works, but adding an extra commit after approval does not.

An approval can also be recorded from the request page in the browser when the
signed-in account has maintain access. The approver is the session's account id, not
a name from the page.

An approval is stored at `approvals/<account-id>.md`. Only the account named in
that path can create, change, or remove it. `request.md` records the author's
account name in `author` and their id in `author_id`; the page shows the author's
display name, but neither field carries authority. An admin can repair an
approval, and the override is recorded in `data/audit.log`.

The request page shows:

- the changes compared with the branch it would merge into,
- CI checks for the head commit,
- how many approvals are required and who approved which commit,
- whether the branch still merges cleanly.

Vole checks the last item with Git itself, without touching a working copy. It is
shown for information, not enforced. Vole leaves it out when it cannot answer — for
example, if the base branch no longer exists.

## Review comments

```sh
vole change comment <id> -m "Does this hold for the empty repository case?"
vole change comment <id> -m "Good catch, amended."     # prints the comment id
vole change edit-comment <id> <comment-id> -m "Rephrased."
vole change rm-comment <id> <comment-id>
```

Only the author can edit or delete a comment. An admin can override that, and the
override is recorded in `data/audit.log`. Comments appear on the request page with
an anchor for each one (`#c-<ulid>`).

You can attach a comment to a line on either side of the diff:

```sh
vole change comment <id> -m "this drops the check" \
  --path internal/auth.go --line 88
vole change comment <id> -m "and this was the old line" \
  --path internal/auth.go --line 88 --side old
```

The comment remembers the version of the file it was written about, not just the
line number. If the file changes, the web page marks the comment as out of date.
The CLI needs the commits in your clone; if they are missing, it tells you to run
`git fetch` instead of guessing.

## Branch rules

```sh
vole admin acl protect demo refs/heads/main   # protect a branch
vole admin acl approvals demo 2               # require two approvals
vole admin acl approvals demo 0               # back to admin-only
vole admin acl checks demo on                 # also require passing CI checks
```

Admins can push a protected branch directly. Every merge through review is
recorded in `data/audit.log` with the request id and approvers. For the runner
allowlist behind required checks, see
[Runners](runner.md#who-can-run-jobs-and-report-results).
