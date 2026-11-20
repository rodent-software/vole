# Agent instructions

This repository uses **Vole** as its forge. Read [CONTRIBUTING.md](CONTRIBUTING.md)
and run `vole guide` before writing. The guide is the forge's rules — identity
and role, branch naming, how to name work, and what landing refuses — and it
ships with the binary, so it is the copy that cannot go stale. This file is only
what is true of this repository, which is why it is short.

## This repository

- [CONTRIBUTING.md](CONTRIBUTING.md) is the canonical workflow: issues, change
  requests, review, CI, and releases.
- Use the `vole` on your `PATH`, installed or built from this checkout. Do not
  build a second copy into the repository.
- Run the checks before pushing: `vole workflow check`, then
  `vole workflow run verify` when a container runtime is available.
- `docs/cli.md` and `docs/agents.md` are generated and compared by CI. Regenerate
  them with `vole help --markdown` and `vole guide --markdown`; see
  [DEVELOPMENT.md](DEVELOPMENT.md).

## Where to look

- [CONTRIBUTING.md](CONTRIBUTING.md) — issue, change-request, review, CI, and
  release workflow
- [docs/cli.md](docs/cli.md) — full CLI reference
- [docs/issues.md](docs/issues.md) — issue workflow
- [docs/reference/issue-format.md](docs/reference/issue-format.md) — issue format
  and rules
- [docs/change-requests.md](docs/change-requests.md) — review workflow
- [docs/reference/change-requests.md](docs/reference/change-requests.md) —
  approval flow
- [docs/workflows.md](docs/workflows.md) — workflow format
- [docs/runner.md](docs/runner.md) — CI runners and job trust
- [ARCHITECTURE.md](ARCHITECTURE.md) — trust model and storage layout
- [RELEASING.md](RELEASING.md) — Vole release engineering
