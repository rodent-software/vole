---
title: "Ship the front door without installing it"
state: merged
author: keenan
base: main
head: 09610c0f2f7abc5c729973a6a8680d25ed41571f
head_ref: ssh-front-door-packaging
closes:
  - 01M7N9HRYQZSSW34RM019N11DN
created: 2026-11-17T22:07:51Z
merged_base: c5f2c5d49be1d35a0a54fd70029ac9311647194e
merged_head: 09610c0f2f7abc5c729973a6a8680d25ed41571f
merged_by: keenan
merged_at: 2026-11-17T22:13:24Z
---
## Why

The front door runs (#305), but nothing puts it on a machine: no `git` account, no login shell, no socket directory, no sshd configuration. This is the packaging half, and it stays opt-in everywhere.

## The drop-in is rendered, not written twice

`internal/sshdconfig` produces the whole file; the package ships the output of `Render(PackageDefaults())` as `/usr/share/vole/sshd/vole.conf`, and a test compares the two files byte for byte. So the `Match` block, the account, the binary path, and the config path cannot drift from what `ssh-authorized-keys` is given. `go test ./internal/sshdconfig -update` is the only way it should ever change.

It is **shipped, never installed**. Putting a `Match` block into somebody's sshd is their decision, and the header states where it must go: appended **last** to `/etc/ssh/sshd_config`. That is not fussiness — a `Match` block applies to everything after it, so an `Include` in `sshd_config.d/` (which Debian and RHEL put near the top) would silently scope every later global directive to the matched user.

There is also a real check that sshd accepts it: `TestSshdAcceptsTheDropIn` runs `sshd -T -f <config> -C user=git,…`, which is the only form that actually applies a `Match` block to the dump, and asserts the six hardening directives survived. It skips with a message when `sshd` or `ssh-keygen` is absent, which is the case in the verify image; it has not been able to run here.

## The account

- `git:git`, system account, no access to `/var/lib/vole`, shell `/usr/lib/vole/ssh-shell`.
- An existing `git` account is left **exactly** as it is, shell included, with a message pointing at `ssh_user`. Taking it over would break whatever forge created it; pointing its shell at Vole would make sshd hand it keys Vole answers for.
- `/run/vole` is created `vole:git 2770` at install and by `tmpfiles.d` at boot. The setgid bit is the mechanism that gives the socket the group both sides share — the service's own primary group is `vole`.
- The unit gets `SupplementaryGroups=git` and `ReadWritePaths=/run/vole`. The second is not optional: `ProtectSystem=strict` makes `/run` read-only for the unit, so without it the service cannot create the socket.
- No new capability. sshd owns 22; this process only answers on a Unix socket, which is now said in the unit where the `CAP_NET_BIND_SERVICE` recipe lives.

## The shell wrapper

`ssh_user` is an account name, and `pw_shell` is a path — it cannot hold `vole ssh-shell`. So the package ships `/usr/lib/vole/ssh-shell`, three lines of `sh` that `exec /usr/bin/vole ssh-shell "$@"`. That subcommand is what recognises the printed forced command and refuses everything else (#304), and sshd's `-c` call reaches it through the wrapper untouched.

## Cloud-init: one port, two shapes

`render.sh` takes `SSH_PORT`, defaulting to `2222`. With `2222` the templates render what they always did. With `22` they name no port at all: the runner's `--remote`, its `ssh-keyscan`, the forge's `ssh_addr`, and the final clone URL all switch together. `check-deploy.py` renders **both** flavours and fails if the front-door render still says `2222` anywhere, or if the runner's remote keeps a port. Both forge configurations also carry the commented front-door block.

## Checks added to `check-deploy.py`

- one account name across four files: postinstall creates it, `tmpfiles` gives `/run/vole` that group, the unit takes that group, the drop-in matches it;
- the package ships the drop-in, the wrapper, and the tmpfiles rule, and writes nothing into `/etc/ssh`;
- `sh -n` on `postinstall.sh` and `ssh-shell`, both of which run as root or as a login shell.

## Verification

- `gofmt -l .` clean; `go vet ./...`, `go build ./...` clean.
- `CGO_ENABLED=1 go test -tags sqlite_fts5 -race -count=1 ./...` — pass.
- `python3 scripts/check-deploy.py`, `python3 scripts/check-links.py` — pass.
- `./vole workflow run verify` — **passed, all steps**, including the `packages` step, which builds the `.deb` and `.rpm` from the modified `nfpm.yaml` and so validates the new contents entries and modes.

Not run here: the `sshd -T` test (no sshd on this machine; it skips rather than passing), and a real install, which needs a machine where the package manager can create accounts.

## Not here

`docs/deploy/index.md`, the migration, and the rollback are #307. Until then the steps live in the shipped drop-in's header and in `docs/packaging.md`.

Closes #306. Part of #302.
