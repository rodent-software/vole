---
title: "Rewrite the contributor, development, and README front-door docs"
state: closed
author: keenan
created: 2026-11-13T19:05:04Z
assignees:
  - keenan
---
The three front-door documents have grown as the project did, and they now
describe an older shape of Vole.

- `README.md` leads with "small, fast, resilient" and links a generic docs
  index, without saying what Vole is, what it stores in the repository, or
  where a new reader should start.
- `DEVELOPMENT.md` assumes the reader already knows the SQLite build tags and
  offers no path from a checkout to a running instance, no way to run a single
  package or test, and no instructions for the generated CLI reference or the
  link check.
- `CONTRIBUTING.md` mixes the identity check with issue conventions, describes
  fuzzing and license work that now belongs in the development guide, and never
  states the review rules in the order a contributor meets them.

Rewrite the three as one narrative: what Vole is and how it stores work
(README), how to build, test, and run it (DEVELOPMENT), and the order of
operations for a contributor from identity check to landing a reviewed change
(CONTRIBUTING).

## Scope

- `README.md`: state the problem Vole solves and the `main`/`vole` branch
  split, keep the preview warning and scope limits, and replace the loose link
  list with a "start here" table pointing at getting started, deployment, user
  docs, the CLI reference, development, and contribution.
- `DEVELOPMENT.md`: add prerequisites, build, test (whole suite and one
  package), a throwaway instance with `dev_only`/`dev_login`, a code map, and
  the documentation checks (link check, generated `docs/cli.md`, fuzzing).
- `CONTRIBUTING.md`: restructure into numbered steps, point at the development
  guide for build and check details instead of repeating them, and keep the
  rules on branch names, `--closes`, approval, and forced pushes.

## Acceptance criteria

- [ ] Every relative link in the three files resolves, and each anchor used
      (`docs/architecture.md#scope`, `docs/issues.md#numbers`, …) exists.
- [ ] `python3 scripts/check-links.py` passes.
- [ ] The commands the documents show exist with the options shown
      (`vole admin init --dir`, `vole admin repo create --owner`,
      `vole issue assign`, `vole change update --closes`).
- [ ] `DEVELOPMENT.md` names the tags the build and test commands actually
      need, and the verify workflow steps it does not run locally.
- [ ] No rule or boundary from the previous versions is silently dropped.
