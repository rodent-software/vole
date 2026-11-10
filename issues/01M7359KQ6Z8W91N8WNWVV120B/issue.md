---
title: "Generate the CLI reference and help from one command table"
state: closed
author: keenan
created: 2026-11-10T16:40:09Z
labels:
  - cli
assignees:
  - keenan
---
The CLI reference is hand-written, and so is every usage string in `cmd/vole`. They already disagree: `vole help` does not list `run list`, `run show`, or `run logs`, though all three exist and `vole run -h` documents them.

## Why

There are 18 independent sources of CLI usage text — 10 `*Usage()` functions, 8 `*Usage` consts — plus 54 inline `"usage: vole …"` strings in error paths. `flagSpec` carries `long`, `short` and `boolean` only, so no flag has a description in the binary; the descriptions exist only in `docs/cli.md`. Adding a flag therefore means editing the help, the reference, and, for some groups, a third hand-written accepted-flag list (`issueFlags`, `changeFlags`, `accountFlags`, `repoFlags`, and the inline lists in `run` and `secret`).

The drift is not hypothetical: the top-level `vole help` summary omits `run list`, `run show` and `run logs`.

## Scope

- One declarative table in the CLI: per group and subcommand, a synopsis, the flags it accepts (with argument and one-line description), notes, examples, and links to the guide pages.
- `vole help`, `vole <group> -h` and `docs/cli.md` all render from that table. Group help gains a per-flag **Options** section, which the CLI has never had.
- `checkAllowed` validates a subcommand's flags against the table instead of a per-group list, so a flag the parser accepts but the table does not document is an error rather than a silent omission.
- `vole help --markdown` writes `docs/cli.md`; the verify workflow regenerates it and fails when the committed file differs, so the reference cannot go stale.
- Tests: every documented flag appears in its subcommand's synopsis, every flag the parser accepts is documented, and the option tables and the parser agree.

## Acceptance criteria

- [ ] `docs/cli.md` is generated from the binary, and a verify step fails when the committed file is stale.
- [ ] `vole help` lists every command, including `run list`, `run show` and `run logs`.
- [ ] Every flag has a one-line description, printed by `vole <group> -h`.
- [ ] As a command's usage text is replaced by the table, its synopsis and notes stay byte-identical apart from the new Options section.
- [ ] `vole workflow check` and `vole workflow run verify` pass.

## Out of scope

The workflow reference and the image reference: they describe declarative YAML schemas, not the CLI's surface. Also out of scope is any change to what a command does.
