---
title: "Correct the front-door steps the deployment proved wrong"
state: merged
author: keenan
base: main
head: 8a4af42e3ce2baa444d46b048c55c6dd90298ca7
head_ref: frontdoor-docs-reload
created: 2026-11-17T23:00:52Z
merged_base: 16a92c6f424836fdaf267be21e6acff022655300
merged_head: 8a4af42e3ce2baa444d46b048c55c6dd90298ca7
merged_by: keenan
merged_at: 2026-11-18T04:16:56Z
---
## Why

Two instructions in the front-door steps fail on a real machine. Both were found by following the page on the forge and the runner while cutting them over (#313, #314), not by reading it.

## `systemctl reload sshd` is not a unit on Ubuntu 24.04

The service is `ssh`; `sshd` only exists on RHEL and friends. The cutover stopped there with `Unit sshd.service not found`.

- `docs/deploy/index.md` now reloads `ssh` and names the RHEL spelling in a comment and in the prose.
- The drop-in's header (`internal/sshdconfig`, and the shipped `packaging/sshd/vole.conf` regenerated from it) says the same thing where the operator reads it first.

## A repository-scoped command needs the repository in its remote

`vole whoami --remote ssh://git@host` answers `"ssh://git@host" names no repository` — and so do `vole secret`, `vole run list`, `vole run rerun`, and anything else that resolves the remote to a repository. Only `vole admin` and `vole runner` take the instance alone.

The deploy page's portless examples were a block of look-alike commands where one of them happened to work, so it read as if they all did. They now name the repository, and the difference is stated:

```sh
vole whoami --role --remote ssh://forge.example.com/demo.git
vole secret list demo --remote ssh://forge.example.com/demo.git
vole change show 42 --remote ssh://forge.example.com/demo.git
vole run list --remote ssh://forge.example.com/demo.git
vole admin --remote ssh://forge.example.com account invite admin
vole runner --remote ssh://forge.example.com
```

The "check the three answers" block had the same mistake, with `vole whoami` and no repository.

## Not changed here

The CLI itself. `vole admin` accepting a bare host while `vole whoami` does not is inconsistent, but making repository-scoped commands accept a host-only URL is a behaviour change, and today it would let `whoami` claim a role for a repository it was never told about. Worth an issue if it annoys anybody; the docs should not paper over it either way.

## Verification

- `gofmt -l .`, `go vet ./...` clean; `go test -tags sqlite_fts5 -race ./...` pass (the drop-in golden test regenerated from the renderer).
- `python3 scripts/check-deploy.py`, `python3 scripts/check-links.py` pass.
- `mkdocs build --strict` passes.
- Every command in the changed blocks was executed against the live forge over port 22 before this was written.
