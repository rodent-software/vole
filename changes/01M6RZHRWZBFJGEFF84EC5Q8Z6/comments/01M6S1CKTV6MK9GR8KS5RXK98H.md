---
author: keenan
created: 2026-11-06T18:19:28Z
reply_to: ""
---
Dropped the Terraform configurations as asked. `deploy/` is now cloud-init and containers only.

What changed:

- The three Terraform trees are gone, with their provider lock files.
- The verify image loses the pinned Terraform download (and `unzip` and `gettext-base`, which existed for it), and the `deployment files` step is now just `python3 scripts/check-deploy.py` — no network, no credentials, no tool to pin.
- `.gitignore` and the link checker lose their `.terraform` entries.
- `deploy/README.md` states why: a first-boot file is the same work Terraform described, without a provider, a state file, or a cloud token with account write access.

The guides are rewritten rather than patched, because the shape changed:

- **Index** (`docs/deploy/README.md`) leads with "a rendered file, pasted into a console", and gains a section that did not exist before: **first boot happens once**. Editing the file afterwards does nothing, so a later change is `$EDITOR /etc/vole/vole.toml` + `systemctl restart vole`, and a first-boot change means a new machine.
- **Hetzner, DigitalOcean, AWS** are console walkthroughs now: which image, which size, where the user-data field is, and a firewall table — Hetzner and DigitalOcean leave a new machine open, AWS gives it a group that allows nothing inbound, so that table is load-bearing rather than advice.
- **CI runners** leads with `render.sh runner` and keeps the by-hand path under it. The `terraform output runner_setup` shortcut is gone, so the registration commands are written out.
- **Any server** no longer frames itself as the fallback for providers "without a Terraform guide".

The `.deb` already carries `vole-runner.service` and `/etc/vole/runner.env`, so the runner path was unaffected.

`vole workflow run verify` passes on the rebuilt image, `check-links` and `check-deploy` pass locally, and `render.sh` still produces working user data for both templates.
