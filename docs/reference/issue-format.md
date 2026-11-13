# Issue format

Issues and their comments are Markdown files on a repository's `vole` branch.
This reference describes their durable identity, storage layout, and validation
rules. For normal issue work, use [Issues](../issues.md).

## Storage layout

```text
issues/<ulid>/issue.md
issues/<ulid>/comments/<ulid>.md
```

An issue contains YAML front matter followed by its Markdown body:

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

Vole quotes titles and other free text so characters such as `#` or a leading
`-` remain data. The issue id is a 26-character ULID containing uppercase letters
and digits, excluding `I`, `L`, `O`, and `U`. Use the full ULID when an
identifier must survive metadata-history rewrites or ambiguous short prefixes.

## Numbers

Issues and change requests share one `#number` sequence, ordered by creation.
The number is derived from the position of the commit that created the entity in
the metadata branch's history; Vole does not store a counter in the issue file.

Two clones of the same history therefore derive the same numbers, and
`vole admin index rebuild` can reconstruct them from Git. Rewriting the branch,
such as an admin redaction force-push, can renumber entities created after the
rewritten commit.

The issue and change lookup commands accept a number with or without `#`, a
full ULID, or a ULID prefix:

```sh
vole issue show 42
vole issue close '#42'
vole change show 1
```

Use `#42` when reading and quoting current work. Use a full ULID in scripts,
commit messages, and `closes:` metadata. `#<ulid>` is also the durable form for a
Markdown link that must survive rewritten history.

## Writes and validation

The CLI and browser use the same metadata writers as the pre-receive hook. A
write reads the current branch, validates the change, and retries if another
writer moved the branch first. Metadata history must remain linear; merge commits
are rejected.

A contributor can create an issue or comment as their own account. A maintainer
can triage issues and write as part of repository maintenance. An admin repair or
override is recorded in `data/audit.log`. Other paths on the metadata branch are
reserved for their documented record types.

Direct Git writes are possible for tooling, but they must produce the same file
layout and metadata and pass the same pre-receive validation. Prefer the CLI or
the `metadata` Go package rather than constructing front matter by string
concatenation.

Force-pushing `vole` requires repository admin and is recorded in the audit log.
It is intended for redaction, not ordinary issue edits.

## Comments

A comment file contains `author`, `created`, and optional `reply_to` metadata.
`reply_to` names another comment in the same issue. The web interface collects a
root comment's descendants beneath it and displays one level of nesting.

Only the comment's author can edit or delete it. Vole compares the author in the
old file with the account behind the SSH key or browser session. An admin can
override this rule to repair a thread, and Vole records the override in the audit
log.

Deleting a comment replaces its body with a tombstone so replies retain their
context. The old text remains in Git history, and a deleted comment cannot be
edited. Deletion is not redaction; redaction requires an audited metadata-history
rewrite.

The issue author or a maintainer can edit the issue's title and description
without changing its discussion, labels, or assignees. Closing, relabeling, and
assigning another person's issue are triage actions, not changes of authorship.

## Mentions, links, and search

- `#42` links to the issue or change request with that number through `/n/42`.
- `#<ulid>` links by durable id.
- A commit that mentions an entity id appears as a backlink on its page.
- `@name` links to that account's profile when the account exists.
- Mentions inside code samples remain plain text and do not match workflow
  `mentioned` filters.
- Assignee names use lowercase letters, digits, `-`, and `_`. Retired account
  names remain reserved.

The web issue list filters by state, label, and assignee, and searches issue
titles and bodies. The generated index in `data/index.db` supports those views;
it is not the issue's source of truth.
