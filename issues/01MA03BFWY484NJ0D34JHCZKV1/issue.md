---
title: "Add first-class code coverage reports to CI runs and changes"
state: closed
author: keenan
created: 2026-12-16T18:55:35Z
labels:
  - ci
  - web
assignees:
  - keenan
---
## Problem

Vole can publish arbitrary coverage files through `artifacts:`, but the forge has no understanding of coverage. A run's coverage report is just an opaque download: it is not summarized on the run page, not visible on a change request's changed lines, and not queryable from the CLI. Teams must either inspect the raw file by hand or add an external coverage service, which cuts against Vole's single-binary, self-hosted model.

## Proposed approach

Treat coverage as a typed job output beside `artifacts:`, stored and processed by Vole itself:

```yaml
jobs:
  test:
    platform: linux
    architecture: amd64
    image-file: verify
    steps:
      - run: go test -coverprofile=coverage.out ./...
    coverage:
      path: coverage.out
      format: go-coverprofile
```

- Declare one literal checkout-relative report path and a validated format per job, pinned at enqueue and revalidated by the runner.
- Upload the raw report through the existing runner SSH transfer and content-addressed object store; do not add an external upload API or write per-run data to the `vole` metadata branch.
- Parse the raw report on the server with bounded parsers so format support does not require runner upgrades and reports remain re-parseable.
- Store parsed per-file/line data in the instance DB and keep the raw object as the durable evidence; include it in GC reachability roots and quota accounting.
- Show totals on the run page and changed-line coverage on change-request diffs. Multiple reports on one commit are unioned by line rather than averaging percentages.
- Support Go coverprofile first (Vole dogfoods it), then LCOV/Cobertura behind the same parser model.
- Keep thresholds out of v1 as server-side policy; teams can fail a step using their tool's coverage checker. Any future `minimum:` should fail the job in the runner, not rewrite the immutable run record on the server.

## Acceptance criteria

- `coverage:` is validated at push time and pinned with queued runs.
- A runner uploads the declared report on a successful job; a missing report fails the job.
- The server parses the report, stores a summary and per-file coverage, and records parse errors without discarding the run result.
- The run page shows coverage summary, format, parse status, and a raw report download.
- A change request's Files tab marks newly added lines covered/uncovered and shows changed-line coverage.
- `vole run show` includes the coverage summary.
- Raw coverage objects survive `vole admin gc` and count against repository storage quotas.
- Parser tests cover valid/invalid inputs, path normalisation, and size limits; fuzz targets exercise the parsers.
- `docs/workflows.md`, `docs/runner.md`, and generated `docs/cli.md` are updated.
