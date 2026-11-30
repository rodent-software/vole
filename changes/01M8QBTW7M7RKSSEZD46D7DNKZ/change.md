---
title: "Accept the shared number alias on vole change merge"
state: merged
author: keenan
base: main
head: 1eac85526b68e855bbef356cfd8deffb44643481
head_ref: fix-change-merge-number-alias
closes:
  - 01M7B8J64AM5BC75Y9335107ZV
created: 2026-11-30T23:14:56Z
merged_base: d74e7e231de16fa00366dc8ccc392fc9c637b52d
merged_head: 1eac85526b68e855bbef356cfd8deffb44643481
merged_by: keenan
merged_at: 2026-11-30T23:16:46Z
---
`vole change merge` is the one change verb that lands on the server, and it was
also the one that passed the typed argument straight to `landing.Prepare`.
Prepare reads a ULID, so the `#42` alias every other verb accepts was refused:

    $ vole change merge 1
    vole: requests: no request 1

The integration test added here reproduced that failure first.

The fix resolves the reference where the landing happens, against the
instance's own metadata branch, rather than in a clone that may be stale. The
SSH merge verb now calls `metadata.FindRequest` and passes the canonical ULID
to the plan, the merge-when-ready arm, and the record. `metadata.FindRequest`
accepts a ULID, a ULID prefix, or the shared number with or without `#`, which
is exactly what the help text already promised.

The status verb takes the same path (`GetRequest` to `FindRequest`), so both
server-side change verbs behave the same.

`TestChangeMergeTakesTheNumberAlias` drives two real landings: the first is
merged with `1`, the second with `#2`, and the test checks that each answer
names the right request and that both heads end up in `main`.

Verified with `vole workflow check` and `vole workflow run verify` (all
packages pass).
