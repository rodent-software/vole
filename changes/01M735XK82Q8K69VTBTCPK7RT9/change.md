---
title: "Generate the CLI reference and help from one command table"
state: merged
author: keenan
base: main
head: ccaec20cfec1bed405090aef442c0a34158ac579
head_ref: cli-help-table
closes:
  - 01M7359KQ6Z8W91N8WNWVV120B
created: 2026-11-10T16:51:04Z
merged_base: e48543eec150817b20c17a8b3d4f663be1c11609
merged_head: 50423b7f382edb08fedba068ceff126c367805d0
merged_by: keenan
merged_at: 2026-11-10T17:57:27Z
---
Every CLI surface now comes from the command table in `cmd/vole`: the summary `vole help` prints, each group's `-h`, and the generated `docs/cli.md`. The table holds each subcommand's synopsis, the flags it accepts, and the prose that explains it; a flag's one-line description sits at the spec that parses it.

## What changed

- **One table per command group**, in the file that parses it (`issueGroup`, `runnerGroup`, …). Notes and `See` links moved out of the hand-written usage strings into it.
- **Per-flag descriptions.** `vole <group> -h` now prints an `Options` section with a line per flag, its argument, and which subcommands take it. The CLI has never had this: `flagSpec` carried only `long`, `short` and `boolean`.
- **`checkAllowed` reads the table.** The per-group accepted-flag lists (`issueFlags`, `changeFlags`, `accountFlags`, `repoFlags`, and the inline lists in `run` and `secret`) are deleted; a flag the parser accepts but no subcommand documents is now a refusal.
- **`vole help --markdown`** writes `docs/cli.md`, which is now generated output (622 lines) rather than a hand-written page.
- **verify regenerates and diffs** `docs/cli.md`, so a help change that skips the reference fails the push.
- **`vole help` lists every command.** It previously omitted `run list`, `run show` and `run logs`.

## Tests

`cmd/vole/help_test.go`:

- every flag has a description, a unique long and short name, and an argument exactly when it takes a value;
- every flag in a group's parse table is documented by at least one of its subcommands;
- `checkAllowed` accepts exactly the flags each subcommand lists, for every spelling of every subcommand, including the `protect`/`runners` actions;
- every subcommand's synopsis appears in `vole help`;
- `docs/cli.md` matches the binary's output.

`vole workflow run verify` passes (format, vet, build, licenses, govulncheck, packages, deployment files, markdown links, the new cli-reference step, and the race suite).

## Note for the docs restructure

The registry links to `deploy/README.md` and `getting-started.md`, which is what `main` has. The docs restructure renames both; regenerate with `vole help --markdown > docs/cli.md` after that lands, or after this one, whichever merges second.

Closes #264.
