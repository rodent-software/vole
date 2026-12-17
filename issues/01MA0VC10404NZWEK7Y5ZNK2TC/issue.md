---
title: "Use guest slugs instead of platform/architecture"
state: closed
author: keenan
created: 2026-12-17T01:55:19Z
assignees:
  - keenan
---
Workflow jobs currently declare their guest with two separate fields, `platform:` and `architecture:`. They are always required together, and a matrix was proposed to run the same job across several guests, but the explicit-job model already covers that need and a matrix adds substantial extra semantics.

## Design

Replace the pair with one typed slug:

```yaml
jobs:
  test:
    guest: linux-amd64
    image: paca://forge.example.com/paca/images/alpine:3.22
    steps:
      - run: go test ./...
```

Supported workflow slugs are `linux-amd64`, `linux-arm64`, and `macos-arm64`. Windows guests remain refused by validation until a Vole executor can run them. The slug is parsed into the existing internal platform/architecture pair, so the scheduler, lease wire, image guest check, and run records do not change.

The older `platform:`/`architecture:` pair remains accepted while existing workflow files migrate; using both spellings on one job is rejected. The repository's own `.vole/workflows` files switch to `guest:` in a follow-up once the deployed instance understands it (pre-receive still runs the old validator during this change).

No matrix: jobs stay independent. For the same steps on several guests, write one job per guest and share fields with YAML anchors and merge keys:

```yaml
jobs:
  paca-linux-amd64: &paca
    guest: linux-amd64
    image-file: paca-linux-amd64
    steps:
      - run: go test ./...

  paca-linux-arm64:
    <<: *paca
    guest: linux-arm64
    image-file: paca-linux-arm64

  paca-macos-arm64:
    <<: *paca
    guest: macos-arm64
    image-file: paca-macos-arm64
```

Local runs use `--guest <os>-<arch>` instead of `--platform` and `--architecture`.

## Acceptance

- `guest:` parses and validates valid slugs, rejects bad/unsupported slugs, and produces the same pinned Platform/Architecture fields as before.
- Legacy `platform:`/`architecture:` remains accepted; mixing spellings fails.
- Local `vole workflow run --guest linux-amd64` overrides the offered guest, and the generated CLI reference is updated.
- Documentation replaces the platform/architecture reference with `guest`, documents YAML merge-key reuse, and removes matrix from the plan.
