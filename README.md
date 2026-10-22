# Vole

A small but powerful software forge built on Git.

## About

Vole turns a git repo into a fully functional software forge.

- CI / CD workflows that run anywhere
- Replicated issues, change requests, and ACLs stored as git objects
- Integrated LFS support for release artifacts and CI / CD logs
- Every repo is a hosted website for landing pages and docs
- Asymmetric keys and digital signatures keep every change auditable

## Roadmap

See [docs/roadmap.md](docs/roadmap.md) for the phased implementation plan.

## Status

**Phase 1 is implemented.** Vole is a working git remote with access control.

Working today:

- Smart HTTP clone / push / fetch with a stock `git` client
- Users, personal access tokens, and web sessions
- Per-repo roles (read / write / admin) stored *in the repository* at
  `refs/vole/acl`, so access rules travel with a clone
- Policy enforced in `pre-receive`, so a rejected push moves no refs at all
- Protected refs, per-blob size limits, push size cap, push concurrency limit
- Repo create / rename / delete, and a web browser for files and history
- A derived SQLite index that can be deleted and rebuilt from the repos
- An instance ed25519 key generated at first boot (used for metadata signing in
  Phase 7)

Not yet: issues, change requests, CI, LFS, static sites, signature verification.

## Try it

```sh
go build -o vole ./cmd/vole

./vole init -dir .                      # writes vole.toml
VOLE_PASSWORD=correct-horse ./vole user create you
./vole repo create demo -owner you
./vole serve                            # http://127.0.0.1:8080
```

Create a token to use as your git password:

```sh
./vole user token you -scope write
git clone http://you:<token>@127.0.0.1:8080/git/demo.git
```

A single-user instance treats that user as the instance admin, so a fresh
install is usable without editing config. On a multi-user instance, list
admins under `admin_users` in `vole.toml`.

Run everything before pushing:

```sh
./scripts/ci.sh
```

