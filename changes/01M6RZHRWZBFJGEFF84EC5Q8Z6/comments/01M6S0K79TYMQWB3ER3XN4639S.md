---
author: keenan
created: 2026-11-06T18:05:36Z
reply_to: ""
---
Added a runner to this change, in two commits after the initial review request.

`-var runner=true` now creates a second machine beside the forge, and the package
carries a `vole-runner.service` so the runner is something you enable rather than
something you babysit in a terminal.

The parts worth a reviewer's attention:

**The unit is inert until configured.** It reads `/etc/vole/runner.env` and an
`ExecStartPre` refuses to start with `runner is not configured: set
VOLE_RUNNER_ARGS in /etc/vole/runner.env`. The alternative — a usage-error restart
loop every 10 seconds — makes `journalctl` useless exactly when someone is looking
at it. The arguments live in that file, not in the unit, so one unit serves every
machine; systemd splits an unquoted `$VOLE_RUNNER_ARGS` at spaces, which is the
expansion the systemd docs describe for this.

**A dedicated account, not the packaged `vole` account.** Rootless Podman needs a
home directory and a range of subordinate ids, and the packaged account has
neither on purpose. It also means a job that escapes its container does not find
the forge's account on the same disk. The account's setup is
`useradd` + `usermod --add-subuids/--add-subgids`, guarded so a second run does
not duplicate the range.

**The host key is pinned once, never re-scanned.** `ssh-keyscan` at first boot with
a retry loop, into `/etc/vole/runner_known_hosts`, and `--known-hosts` points there.
Re-scanning at every start would trust whatever answers, which is the boundary
`docs/runner.md` says a runner must not cross. If the instance was not reachable
within the retry window, the boot log says to run `systemctl restart vole-runner`
once it is, rather than silently trusting a later answer.

**Registration stays manual, and it is the only part that could be automated.**
The allowlist is per repository and none exist at first boot, so the boot script
cannot finish the job. `terraform output runner_setup` prints the three commands
with this apply's addresses:

```
ssh root@<runner> cat /var/lib/vole-runner/.ssh/id_ed25519.pub \
  | vole admin --remote ssh://git@<domain>:2222 account create ci-runner-1 --bot --key -
vole admin --remote ssh://git@<domain>:2222 acl runners add <repo> ci-runner-1
vole admin --remote ssh://git@<domain>:2222 acl set-role <repo> ci-runner-1 read
```

**Three files describe one runner, so CI checks that they agree.**
`check-deploy.py` now renders both templates and asserts that the template's
arguments, the unit's `ExecStart`/`EnvironmentFile`, and the packaged example all
name the same things `VOLE_RUNNER_ARGS` and the same `known_hosts` path. Drift
there produces a machine that is enabled, running, and taking nothing — which looks
exactly like a runner that is working.

Rehearsed: `systemd-analyze verify` on the unit (the only complaint is that
`/usr/bin/vole` is not installed on this host), the account setup and key
generation twice in `debian:13-slim` with no duplicate subuid range, the
`ExecStartPre` message with and without arguments, the `.deb` contents, `terraform
validate` in all three configurations, and `vole workflow run verify` in full.

Defaults I chose that are reviewer decisions: `runner_network` defaults to `bridge`
(most real jobs fetch dependencies, and a bridge runner still gives a job that asks
for none no network), and the runner defaults to the same machine size as the
forge, with `runner_type` to raise it for builds.
