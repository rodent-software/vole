# Issues

Your issues belong to the repository, not to a vendor. They clone with the code,
keep working when a hosting service has an outage, and stay readable in any text
editor.

An issue is a Markdown file stored on a special branch called `vole`. Every clone
of the repository carries the issues and their history, so there is no separate
issue database to back up.

## Where issues live

```text
issues/<ulid>/issue.md           # the issue
issues/<ulid>/comments/<ulid>.md # a comment
```

Here is a complete issue:

```markdown
---
title: "Nothing renders on the docs page"
state: open
author: you
created: 2026-10-22T21:30:00Z
labels:
  - bug
---
Steps to reproduce...
```

The top section, between the `---` lines, is YAML metadata. The rest is the
Markdown body. Titles and other free text are always quoted, so characters like
`#` or a leading `-` cannot change the meaning of the file.

An issue id is a 26-character ULID. It uses uppercase letters and digits, but not
`I`, `L`, `O`, or `U`. A UUID will not work.

## Writing an issue without the CLI

```sh
git switch --orphan vole
ID=01M5JR2JK29KKMAA1T9MDNTPBP
mkdir -p issues/$ID
cat > issues/$ID/issue.md <<'MD'
---
title: "Nothing renders on the docs page"
state: open
author: you
created: 2026-10-22T21:30:00Z
labels:
  - bug
---
Steps to reproduce...
MD
git add -A
git commit -m "issue: docs page blank"
git push origin vole
```

Vole checks the file when you push. If someone else pushed first, the CLI puts
your change on top of theirs and tries again.

## From the browser

When browser sign-in is enabled (see [Accounts and access](accounts-and-access.md#browser-sign-in)),
a signed-in contributor or maintainer can open an issue or comment from the
repository's issue page. The author is the account whose passkey opened the
session; the form cannot choose a different name. The change is written with the
same metadata writer the CLI uses, so it is the same file on the same branch.

## Using the CLI

```sh
vole issue new --title "Nothing renders on the docs page" -m "Steps..." -l bug -a wilbur
vole issue comment -m "Also affects search" 01M5JR2JK29KKMAA1T9MDNTPBP
vole issue edit-comment 01M5JR2JK29KKMAA1T9MDNTPBP 01M5N1PRC4GJPZNEEG8PR8J4D6 -m "Corrected."
vole issue rm-comment 01M5JR2JK29KKMAA1T9MDNTPBP 01M5N1PRC4GJPZNEEG8PR8J4D6
vole issue edit 01M5JR2JK29KKMAA1T9MDNTPBP --title "A better title" -l bug -l docs
vole issue assign 01M5JR2JK29KKMAA1T9MDNTPBP wilbur
vole issue unassign 01M5JR2JK29KKMAA1T9MDNTPBP wilbur
vole issue close 01M5JR2JK29KKMAA1T9MDNTPBP
vole issue reopen 01M5JR2JK29KKMAA1T9MDNTPBP
vole issue list --state open -l bug --assignee wilbur --format '%(shortid) %(title)'
vole issue show 01M5JR2JK29KKMAA1T9MDNTPBP     # a prefix is enough
```

`--format` understands `%(id)`, `%(shortid)`, `%(state)`, `%(author)`, `%(title)`,
`%(labels)`, `%(assignees)`, and `%(created)`.

The CLI commits and pushes for you. It uses the account your SSH key belongs to,
not the name in `git config`. If you want to commit without pushing, add
`--no-push`.

You can also create an issue in a new directory with no remote configured:

```sh
git init bug-report
cd bug-report
vole issue new --title "the docs page is blank" \
  --remote ssh://git@forge.example.com/demo.git
```

## Rules

- Issues and comments live under `issues/` and `requests/` on the `vole` branch.
  Other paths are rejected. Releases and CI records have their own paths, written
  by Vole.
- History on the `vole` branch must be linear. Merge commits are not allowed.
- Force-pushing `vole` requires repository admin and is recorded in
  `data/audit.log`. It is meant for redaction, not normal work.
- Writing `#<ulid>` in a body links to that issue. Commits that mention an id are
  shown as backlinks on the issue page.
- An assignee must be a valid account name: lowercase letters, digits, `-`, and
  `_`. The name is stored as written because account names are never reused. A
  value that is not an account name cannot be an assignee.
- The web page can filter by state, label, and assignee, and search titles and
  bodies.

## Comments

A comment is a file at `issues/<id>/comments/<ulid>.md` with `author`,
`created`, and optionally `reply_to` metadata. `reply_to` names any comment in
the same thread. The web renders one level of nesting by collecting a root's
descendants beneath it.

Only the author of a comment can edit or delete it. Vole compares the author on
the old version of the file with the account behind the SSH key. An admin can
override this, for example to repair a thread after someone leaves, and the
override is recorded in `data/audit.log`.

Deleting a comment replaces it with a tombstone ("Comment deleted") so replies
keep the thread they answer. The text remains in Git history, and a deleted
comment cannot be edited. Editing a comment does not add an "edited" field; the
commit carries the time. Deleting is not redaction. Redaction means an admin
force-push.

The web comment menu offers Reply, Copy, Edit and Delete. Editing and deleting
are limited to the author or an admin, and deletion leaves a tombstone so replies
keep their thread.

The issue itself works differently. Closing, relabeling, or assigning someone
else's issue is normal triage, not a claim of authorship.
