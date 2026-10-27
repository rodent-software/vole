---
title: "Take --config anywhere in a resource command, not just after it"
state: merged
author: keenan
base: main
head: 0f8054ad50c69af9474d730b76ef74681d89fc4e
head_ref: 01M5XCJVEZAX8SQNQMDZZF9FRJ-admin-config
closes:
  - 01M5XCJVEZAX8SQNQMDZZF9FRJ
created: 2026-10-27T15:30:07Z
merged_base: 43597e5bbd6457fe184f24508aefdea2fdb33b8c
merged_head: 0f8054ad50c69af9474d730b76ef74681d89fc4e
merged_by: keenan
merged_at: 2026-10-27T15:32:02Z
---
`vole admin --config P account list` exits 129 with `unknown account subcommand
"--config"`. The admin namespace peels `--config` out of the command line — it
belongs to the namespace, not the resource — and then handed it back *ahead* of
the subcommand. Every resource command reads its subcommand from the first
argument, so the flag became the subcommand.

The pre-admin spellings had the same defect: `vole account --config P list` broke
identically, because the alias dispatches straight into the same function.

## What changed

The three resource commands that take a subcommand (`account`, `repo`, `acl`) now
peel the config global off the front of their own arguments before reading the
subcommand:

```go
cfgPath, args, err := peelConfig(args)   // before args[0] is the subcommand
...
if f.cfgPath == "" { f.cfgPath = cfgPath }
```

That is the second option in the issue, and it fixes more than the reported line:

- `vole admin --config P account list` — the bug.
- `vole account --config P list` — the alias spelling, broken the same way.
- `vole admin account list --config P` — unchanged, still works, and wins when
  both are given because it is the later value.

`init`, `gc`, and `index` need no change: they parse flags over the whole
argument list and have no subcommand to protect.

With the flag now accepted on either side, the flag parser's documented rule
("options may appear before or after arguments") is true for these commands too,
so the workaround paragraph in `CONTRIBUTING.md` is gone and `docs/cli.md`
records the placement rule next to the `--config` examples.

## Tests

`cmd/vole/admin_test.go` builds two instances with different accounts, so a
listed name proves the flag was *applied* rather than merely accepted, then checks
each placement: before the resource, after the subcommand, `--config=…`, `-c …`,
`-c…`, and the legacy alias spelling — plus `repo list` and `acl show <repo>`,
which the issue's acceptance criteria name. `VOLE_CONFIG` is checked with no flag
at all.

The test is a real regression test: with the four source files reverted it fails
on the first three placements with `unknown account subcommand "--config"`, and
passes with the fix.

## Checks

`gofmt`, `go vet ./...`, `go test ./...`, `vole workflow check`, and
`vole workflow run verify` (7 steps, `-race`) all pass.

Closes #01M5XCJVEZAX8SQNQMDZZF9FRJ
