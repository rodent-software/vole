# Issues

Use issues to plan work, record bugs, and discuss decisions beside the code.
Vole stores every issue and comment as Markdown on the repository's `vole`
branch, so a clone includes both their contents and their history.

<figure class="doc-figure">
  <a href="../assets/screenshots/issue.webp" target="_blank" rel="noopener"><img src="../assets/screenshots/issue.webp" alt="An issue on Vole's own repository with a label, an assignee, and a Markdown description."></a>
  <figcaption>An issue on Vole's own repository: a label, an assignee, and a Markdown description in the browser.</figcaption>
</figure>

Start from a repository clone whose Vole remote is `origin`. You need contributor
access to create and discuss issues, and maintainer access to triage other
people's work. Reads work offline; CLI writes use the SSH identity for `origin`,
not the author name in `git config`.

## Create an issue

Give the issue a title and a Markdown description:

```sh
vole issue new \
  --title "Search returns no results" \
  -m "Steps to reproduce the empty result." \
  -l bug
```

The command prints the issue's durable ID and its number, ending with a line
such as:

```text
filed as #1
```

Use the number in conversation and everyday commands. The examples below use
issue `1` and account `you`; substitute your own values. Use the full
26-character ULID in scripts, commit messages, and durable links. [Numbers](#numbers)
explains the difference.

Repeat `-l` to add more labels and use `-a <account>` to assign the issue. Use
`-F <file>` instead of `-m` to read the description from a Markdown file, or
`-F -` to read it from standard input.

Attach files with a repeated `--attach <file>` option. Files are stored in the
repository's LFS object store and referenced from Markdown by a relative
`attachments/` path, such as `attachments/crash.png`:

```sh
vole issue new --title "Crash with screenshot" \
  -m "The screenshot is in attachments/crash.png" \
  --attach crash.png
```

You can also add a file to an existing issue or one of its comments:

```sh
vole issue attach 1 crash.png
vole issue comment 1 -m "Here is the log." --attach run.log
```

The browser's new-issue, edit, and comment forms offer the same file control, and
each issue and comment lists its attachments with download links.

## Find and read issues

List open issues, then read one:

```sh
vole issue list
vole issue show 1
```

`issue show` prints the description, labels, assignees, and discussion. Comment
headings include the IDs you need for replies and edits.

Filter by label or assignee, or include closed issues:

```sh
vole issue list -l bug
vole issue list --assignee you
vole issue list --state all
```

Format a compact list for a terminal or script:

```sh
vole issue list --format '%(number) %(state) %(author) %(title)'
```

```text
#1 open you Search returns no results
```

An issue ID can be a number, a full ULID, or an unambiguous ULID prefix. Quote a
number written with `#` so the shell does not treat it as a comment:

```sh
vole issue show '#1'
```

Use `--remote <name>` when the clone has more than one Vole remote. The browser
redirects a unique ULID prefix in an issue or change-request URL to the
canonical full-ID page. The browser's issue list provides the same state, label,
and assignee filters, plus search across titles and bodies.

## Discuss an issue

Add a comment:

```sh
vole issue comment 1 -m "I can reproduce this on the latest commit."
```

The command prints the new comment ID after `commented on …`. You can also find
it in `vole issue show 1`. Use that ID, or an unambiguous prefix, to reply:

```sh
vole issue comment 1 --reply-to <comment-id> \
  -m "That case is covered now."
```

Edit or delete one of your own comments:

```sh
vole issue edit-comment 1 <comment-id> -m "Corrected reproduction steps."
vole issue rm-comment 1 <comment-id>
```

Only a comment's author can edit or delete it; an administrator override is
recorded in the audit log. Deletion leaves a tombstone so replies retain their
thread. The old text remains in Git history, so deletion is not redaction.

## Triage an issue

Correct the title or replace the description:

```sh
vole issue edit 1 --title "Search returns no results for an exact match"
vole issue edit 1 -m "Updated reproduction steps."
```

Set the complete label list with repeated `-l` options:

```sh
vole issue edit 1 -l bug -l search
```

This example replaces the existing labels with `bug` and `search`; it does not
append to them. Omit `-l` to leave labels unchanged. Other fields that you omit
also stay unchanged.

Assign or unassign accounts:

```sh
vole issue assign 1 you
vole issue unassign 1 you
```

Close the issue when the work is done, or reopen it if the problem returns:

```sh
vole issue close 1
vole issue reopen 1
```

Contributors can manage issues they authored. Maintainers can triage any issue.
The browser offers the same actions under the same role rules.

To close an issue automatically when a change lands, link it with the change
request's `--closes` option. Writing `Fixes #1` in a description is only prose.
See [Link issues to a change](change-requests.md#link-issues-to-a-change).

## Mention people and link work

Issue descriptions and comments support Markdown, account mentions, and work
links:

- `@you` mentions an account and links to that profile when the account exists.
- `#1` links to the issue or change request with that number.
- `#<ulid>` links to the issue or change request with that full durable ID, even
  if metadata history is later rewritten. Both forms resolve to the correct kind
  of page.
- A commit that mentions an issue or request ID appears as a backlink on its page.

Mentions inside inline code or fenced code blocks remain plain text. They also
do not match workflow `mentioned` filters. See
[React to repository events](workflows.md#react-to-repository-events) for
issue-driven automation.

## Issue format

The CLI and browser are the normal way to write issues. The CLI commits to
`vole` and pushes over SSH; the browser uses the same writers on the server.
Both enforce authorship and role rules and serialize concurrent updates. Read
commands such as `issue list` and `issue show` use the clone directly and work
without a network.

Each issue and comment is a separate file:

```text
issues/<ulid>/issue.md
issues/<ulid>/comments/<ulid>.md
issues/<ulid>/attachments/<path>
issues/<ulid>/comments/<ulid>/attachments/<path>
```

An attachment is a standard Git LFS pointer on the `vole` branch; the bytes live
in the repository's LFS store. In Markdown, link it relative to the owner using
an `attachments/` path such as `attachments/screenshot.png` (for an image, the
same path in Markdown image syntax). The forge serves it at
`/<repo>/issues/<issue>/attachments/<path>` or the matching comment path.

An issue file contains YAML front matter followed by its Markdown body:

```markdown
---
title: "Search returns no results"
state: open
author: you
created: 2026-10-22T21:30:00Z
labels:
  - bug
assignees:
  - you
---
Steps to reproduce the empty result.
```

A comment file contains `author`, `created`, and optional `reply_to` metadata.
The web interface collects a root comment's descendants beneath it and displays
one level of nesting. A deleted comment carries a tombstone instead of a body.

### Numbers

Issues and change requests share one number sequence, ordered by creation. Vole
derives each number from the position of the entity's creation commit in the
metadata branch's history; the issue file does not store a counter.

Clones of the same history therefore derive the same numbers, and
`vole admin index rebuild` can reconstruct them from Git. Rewriting the `vole`
branch, such as an administrator's redaction force-push, can renumber entities
created after the rewritten commit.

Use `#1` for current conversation and commands. Use a full ULID when a reference
must survive rewritten history or an abbreviated ID might be ambiguous. In
Markdown, `#<ulid>` is the durable link form.

### Writes and validation

The CLI, browser, and pre-receive hook use the same metadata validation. Each
write reads the current branch, validates the change, and retries if another
writer moved the branch first. Metadata history must remain linear; Vole rejects
merge commits on the `vole` branch.

Direct Git writes are possible for tooling, but they must use the documented
layout and pass the same validation. Prefer the CLI or Vole's `metadata` Go
package over constructing front matter with string concatenation. Force-pushing
`vole` requires repository admin and is recorded in `data/audit.log`; that path
is for redaction, not ordinary edits.

The web index in `data/index.db` supports filters and search, but it is derived
state. The files and history on the repository's `vole` branch are the source of
truth.

## Next

- [Change requests](change-requests.md) — propose a branch that resolves an
  issue.
- [Workflows](workflows.md#react-to-repository-events) — run automation when an
  issue or comment changes.
- [CLI reference](cli.md#issues) — look up every issue command and option.
