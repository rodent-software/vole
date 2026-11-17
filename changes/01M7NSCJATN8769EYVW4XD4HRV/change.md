---
title: "Document the front door and the way back"
state: merged
author: keenan
base: main
head: bca53bdad334204063f07158d6885e22c5eb69ff
head_ref: ssh-front-door-docs
closes:
  - 01M7N9HYJ6BNM305HMP53YWCCZ
created: 2026-11-17T22:17:37Z
merged_base: 09610c0f2f7abc5c729973a6a8680d25ed41571f
merged_head: bca53bdad334204063f07158d6885e22c5eb69ff
merged_by: keenan
merged_at: 2026-11-17T22:36:26Z
---
## Why

Everything the front door needs is on `main`, and nothing tells anyone it exists: no deploy steps, no migration, and a runner page that only ever shows `:2222`. This is #307, the last piece of #302.

## A bug in the cloud-init flavour, found while writing the steps

`SSH_PORT=22` only changed the port in the rendered configuration, leaving `ssh_listen` at its default. The result would have been a first boot where Vole tries to bind 22 itself and loses to sshd — a machine that looks configured and serves nothing.

The render now derives the whole mode from that one variable:

- `ssh_listen = "socket"` and `ssh_public_host_key_file` in both configuration files;
- the first-boot script appends `Include /usr/share/vole/sshd/vole.conf`, runs `sshd -t` and reloads sshd, guarded by `SSH_FRONT_DOOR`;
- it checks for the drop-in **before** writing anything, so a package without it leaves the machine as it was with the reason in `/var/log/vole-first-boot.log`.

With the default `SSH_PORT=2222` the render says `ssh_listen = "tcp"`, an empty host-key path, and `SSH_FRONT_DOOR='false'`: the same behaviour as before, now stated.

## What the documentation says

- **`docs/deploy/index.md`** — a `SSH_PORT` row and a render example that uses it; the inbound table split between sshd's 22 and Vole's 2222; a new **Put sshd in front of Vole** section with the request path drawn, the four steps for an existing instance (read the drop-in, append the `Include` **last**, the three settings, restart), the three checks that matter, every remote verb in its portless form, a migration checklist, and the reversal. The troubleshooting rows now name the front-door failure modes: the "no shell" refusal, `AuthorizedKeysCommand` errors in `sshd`'s log, and a remote still holding `:2222`.
- **`docs/deploy/runner.md` / `docs/runner.md`** — `SSH_PORT` for the template, and both `ssh-keyscan` shapes in the host-key section, with the warning that pinning the wrong form fails closed.
- **`docs/operations.md`** — backups gain `/etc/ssh/ssh_host_ed25519_key` for front-door instances; the hardening checklist recommends one SSH endpoint rather than two.
- **`docs/quickstart.md`** — why a development instance stays on 2222.
- **`docs/configuration.md`** — the shipped drop-in, the account the package creates, and what to do about an existing `git`.
- **`docs/packaging.md`** — an upgrade creates the account and `/run/vole` whether or not the front door is used.
- **`ARCHITECTURE.md`** — the key resolves the same way through either endpoint; the forced command runs as an account with no data access, so the single-writer rule survives.

`check-deploy.py` renders **both** flavours and fails if the front-door render still names 2222, omits any of the three settings, or edits sshd when `SSH_FRONT_DOOR` is false.

## Verification

- `python3 scripts/check-deploy.py` — pass (both flavours).
- `python3 scripts/check-links.py` — pass.
- `mkdocs build --strict` — pass, run locally against the pinned requirements.
- `./vole workflow run verify` — **passed, all steps**, including the packages and docs steps.

## What is not here

The design document. #268 has not landed, so there is no `docs/design/sshd-front-door.md` on `main` to mark accepted: adding the file here would collide with that request when it lands, and linking it would be a dead relative link that `check-links.py` rejects. Its header still says "proposed" and its open questions are answered in the comments; the deploy page is now the operational truth.

If #268 lands, the follow-up is two lines: mark it accepted and link it from **Put sshd in front of Vole**.

Closes #307. Part of #302.
