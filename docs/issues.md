# Issues

Use issues to plan work and discuss it beside the code. Vole stores every issue
and comment on the repository's `vole` branch, so clones include their contents
and history.

## Create an issue

From a repository clone, provide a title and description:

```sh
vole issue new \
  --title "Search returns no results" \
  -m "Steps to reproduce the empty result." \
  -l bug \
  -a wilbur
```

Repeat `-l` to add labels and `-a` to add assignees. Use `-F <file>` instead of
`-m` to read a Markdown description from a file.

The command prints the issue's 26-character ULID and its `#number`. Use the
number in conversation and the full ULID in scripts, commit messages, and durable
links. [Issue identifiers](reference/issue-format.md#numbers) explains why a
rewritten metadata history can change numbers.

## Find and read issues

```sh
vole issue list --state open
vole issue list -l bug --assignee wilbur
vole issue list --format '%(number) %(state) %(title)'
vole issue show 42
```

An issue id can be a full ULID, a ULID prefix, or a number with or without `#`.
Quote the `#` form so your shell does not treat it as a comment:

```sh
vole issue show '#42'
```

Read-only commands work offline from a clone. Commands that write metadata use
the SSH identity for the repository remote, not the author name in `git config`.
Use `--remote <name>` when the clone has more than one remote.

## Discuss and edit an issue

Add a comment, reply to one, or correct your own text:

```sh
vole issue comment 42 -m "I can reproduce this on the latest commit."
vole issue comment 42 --reply-to <comment-id> -m "That case is covered now."
vole issue edit-comment 42 <comment-id> -m "Corrected reproduction steps."
vole issue rm-comment 42 <comment-id>
```

The issue author or a maintainer can edit the issue's title and description.
Only a comment's author can edit or delete that comment; an admin override is
recorded in the audit log. Deletion leaves a tombstone so replies retain their
thread, but the old text remains in Git history.

## Triage and close

```sh
vole issue edit 42 --title "Search returns no results for an exact match"
vole issue assign 42 wilbur
vole issue unassign 42 wilbur
vole issue close 42
vole issue reopen 42
```

Maintainers can triage any issue. Contributors can manage issues they authored.
The browser's issue page offers the same actions to the same roles, plus filters
and search across titles and bodies.

To close an issue when a change lands, link it with the change request's
`--closes` option. Writing `Fixes #42` in a description is only prose. See
[Link issues to a change](change-requests.md#link-issues-to-a-change).

## Inspect the underlying files

Each issue is Markdown with YAML metadata:

```text
issues/<ulid>/issue.md
issues/<ulid>/comments/<ulid>.md
```

Use the CLI or browser for normal writes. They preserve authorship rules,
serialize concurrent updates, and push the resulting commit. The
[issue format reference](reference/issue-format.md) documents the files,
validation rules, mentions, backlinks, and comment behavior for tooling authors.

## Next

- [Change requests](change-requests.md) — propose a branch that resolves an
  issue.
- [Workflows](workflows.md#react-to-repository-events) — run automation when an
  issue or comment changes.
- [CLI reference](cli.md#issues) — look up every issue command and option.
