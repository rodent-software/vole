---
title: "Rewrite the front-door docs as one path through the project"
state: merged
author: keenan
base: main
head: b7383c19b91e9879dd4f20f9ccfb96e4381cebbd
head_ref: docs/front-door-rewrite
closes:
  - 01M7B4S415PAZ840QG714MSXA0
created: 2026-11-13T19:11:58Z
merged_base: 3696bd51e923126a236b1b98e6fc066d08e48b21
merged_head: b7383c19b91e9879dd4f20f9ccfb96e4381cebbd
merged_by: keenan
merged_at: 2026-11-13T19:22:39Z
---
The three front-door documents grew as the project did and described an older
shape of Vole: a "small, fast, resilient" README with a generic docs link, a
development guide that began at the build command, and a contributing guide that
mixed identity checks with issue conventions and never stated the review rules in
the order a contributor meets them.

This makes the three one path: what Vole is and how it stores work (README), how
to build, test, and run it (DEVELOPMENT), and the order of operations from
identity check to landing a reviewed change (CONTRIBUTING).

## Implementation

`README.md` states what the binary provides, the `main`/`vole` branch split, what
a clone does and does not carry, the early-preview warning, and the scope limits,
then replaces the loose link list with a "start here" table. The wording and
structure of the rewrite are kept as they were written; only the three targets
that the MkDocs rebuild had moved were retargeted (`docs/getting-started.md` to
`docs/quickstart.md`, `docs/deploy/README.md` to `docs/deploy/index.md`, and
`docs/README.md` to `docs/index.md`).

`DEVELOPMENT.md` adds prerequisites, a clone-to-build path, the whole suite and
one-package test commands, a throwaway instance driven by `dev_only` and
`dev_login`, a code map, the documentation checks, and fuzzing. The MkDocs
section that landed with the docs-site rebuild is kept and extended: the site
builds to `dist/site`, `docs-theme/` supplies the theme, and `mkdocs.yml` owns the
navigation, so a new page needs a nav entry as well as an incoming link. The
"Before you push" and "Run individual checks" lists now name the documentation
build that `verify` runs.

`CONTRIBUTING.md` becomes six numbered steps. Build, test, individual-check, and
fuzzing detail moves to `DEVELOPMENT.md` and is linked rather than repeated, and
the rules on branch names, `--closes`, approval, and forced pushes are stated in
the order a contributor needs them. No boundary from the previous version is
dropped: the safety section keeps the secrets, admin-scope, and data-repair rules,
and "Never force-push `main`, the `vole` metadata branch, or another protected
branch" moved there from the old list.

## Verification

- `python3 scripts/check-links.py` passes; every relative link in the three files
  resolves, including the fragments they use
  (`docs/architecture.md#scope`, `docs/architecture.md#where-data-lives`,
  `docs/architecture.md#using-vole-as-a-library`, `docs/install.md#build-from-source`,
  `docs/issues.md#numbers`, `DEVELOPMENT.md#before-you-push`).
- `mkdocs build --strict` passes in a fresh venv built from `requirements.txt`.
- `./vole workflow check` passes.
- `./vole workflow run verify` passes locally: format, vet, build, licenses,
  govulncheck, packages, deployment files, Markdown links, the generated CLI
  reference, the documentation build, and the race test suite.
- The commands the documents show exist with the options shown: `vole admin init
  --dir`, `vole admin account create`, `vole admin repo create --owner`, `vole
  issue assign`, `vole change update --closes`, `vole help --markdown`. `./vole
  version` prints `0.2.0`, as the build section says. The default listeners the
  throwaway-instance section quotes match `docs/configuration.md`.

Closes 01M7B4S415PAZ840QG714MSXA0.
