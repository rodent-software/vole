---
title: "P2: A job can declare the network it needs"
state: open
author: keenan
created: 2026-11-02T22:24:05Z
labels:
  - ci
  - p2
assignees:
  - keenan
---
## Why

A job that fetches dependencies needs a network; a job that only compiles a tree
does not, and giving it one weakens the only boundary a step has. Today the choice
is made once per machine, by `vole runner --container-network`, so a runner that
takes one job needing the network gives the network to every job it takes.
`docs/runner.md` said "add `bridge` only when a job needs it", which no workflow
could express: the job had no say, and a job that did need one could be handed to a
machine that had none and fail for a reason the author could not see.

This is §5 of #138 ("a way for a job to declare network and resource needs instead
of making them runner flags"). It is also the first thing an LLM coding-agent
workflow needs from the queue, but the field is general: a deploy, a release, and
any `go mod download` want the same promise.

## Scope

- [x] `network: none | bridge` on a job, validated at push time so a value no runner
      can satisfy fails the push rather than leaving the job queued forever.
- [x] Pin the request with the run, so a workflow edited after enqueue cannot change
      what a queued job is allowed to reach.
- [x] Lease a `bridge` job only to a runner that advertises it, and to any runner
      otherwise: a job that asks for nothing keeps the runner's own default.
- [x] Apply the job's request in the runner, and refuse a `bridge` job on a runner
      that cannot provide one instead of running it without the network it asked for.
- [x] Apply the same rule in `vole workflow run`, so a local run either matches CI or
      says what to change on the command line.
- [x] Show it: the workflows page says what a job asks for, the run page says what the
      run declared, and the runner's log line names the mode it used.
- [x] Document it in `docs/workflows.md`, `docs/reference/workflow-reference.md`, and
      `docs/runner.md`, including the two places that claimed a job could already ask.
- [x] The repository's own `verify` and `release` workflows declare `network: bridge`
      instead of relying on how their runner was started.

Not in this change: per-job CPU, memory, or PID limits (§5, same shape, separate
field), and any queue priority for a bridge job that is waiting for a capable runner.

## Acceptance criteria

- A workflow with `network: bridge` is refused when no runner of this instance can
  provide one? No — that cannot be known at push time; it waits in the queue, and the
  runner's startup line and the run page say what it is waiting for.
- A `network: bridge` job is never leased to a runner started with
  `--container-network none`, and a `network: none` job never gets a network from a
  runner that could have given it one.
- A job that declares nothing behaves exactly as it did before this field existed.
- A `vole workflow run` of a job that declares `network: bridge` fails with a message
  naming `--container-network` when the run was started without it.
- `vole workflow check` rejects any other value, naming the field.

## Related

- #138 tracks the rest of the format gaps; this closes the network item.
