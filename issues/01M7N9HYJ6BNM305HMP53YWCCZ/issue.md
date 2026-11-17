---
title: "P2: Document the front door and the migration off 2222"
state: closed
author: keenan
created: 2026-11-17T17:40:56Z
labels:
  - docs
  - p2
assignees:
  - keenan
---
Part of #302. Design: #268. Last, because documentation written before the code settles is the documentation that lies.

## The claim to make true

`ssh://git@forge.example.com/demo.git` with no port — for a clone, for `vole admin --remote`, for `vole runner`, and for a bot job in CI.

## Work

- [ ] `docs/deploy/index.md`: the inbound table drops `2222` for a front-door instance; the worked example stops printing the port; the troubleshooting rows stop naming it.
- [ ] `docs/configuration.md` and `docs/reference/configuration.md`: `ssh_listen` (with its three values and which is the default), what `ssh_addr` now means, `ssh_user`, `ssh_public_host_key_file`. The reference table's `ssh_addr` row currently promises a listener, which stops being the whole truth.
- [ ] `docs/runner.md` and `docs/deploy/runner.md`: `ssh-keyscan` without `-p 2222`, and `--remote ssh://git@host` with no port. The known-hosts line changes shape from `[host]:2222` to `host:22`, and a stale entry is the most likely cause of a first front-door push failing.
- [ ] `docs/operations.md`: the backup section gains `/etc/ssh/ssh_host_ed25519_key`. `data/ssh_host_ed25519_key` is now direct-mode only, and a restore that omits the sshd key hands every job a host key that cannot verify.
- [ ] `docs/quickstart.md`: development stays on 2222 and should say why — the front door is a deployment mode, not the default.
- [ ] `docs/packaging.md`: which accounts the package creates and which it refuses to create.
- [ ] Regenerate `docs/cli.md` after the Internal commands land.
- [ ] Mark `docs/design/sshd-front-door.md` accepted, record the answers to its open questions, and link it from the deploy page. It is currently not in the `mkdocs.yml` nav; MkDocs reports that at INFO so `--strict` tolerates it, but a design nobody can reach is a document that decays.

## Migration section, in the deploy page

- Existing instances stay on direct mode until they opt in.
- Opting in needs a new `known_hosts` entry for `host:22`; the `[host]:2222` entry becomes unused and stays true only if direct mode stays on.
- Remotes drop the port; `vole runner --remote` values drop it too.
- Jobs acting as a bot change nothing: they take the host key from the lease, which is now sshd's.
- The rollback is the reverse of the four steps and is worth writing down, because it is what someone in a hurry needs.

## Acceptance criteria

- Every command in the issue's acceptance criteria appears in the documentation, in the front-door configuration, with no port.
- No page still presents 2222 as how a server is configured; where it survives, it is named as direct mode.
- `python3 scripts/check-links.py` and `mkdocs build --strict` pass.
- Someone who has never seen the design can go from a packaged install to a working port-22 clone using only `docs/deploy/index.md`.
