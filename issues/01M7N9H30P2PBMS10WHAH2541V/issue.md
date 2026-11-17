---
title: "P2: Serve Vole over port 22 through the system sshd"
state: open
author: keenan
created: 2026-11-17T17:40:28Z
labels:
  - deployment
  - p2
  - security
  - tracking
---
Serving Vole over port 22 is designed in #268 (`docs/design/sshd-front-door.md`). That request is docs-only and stops at a set of boundary and configuration questions, so it cannot be implemented until those are answered. This issue is the implementation, split into parts that each keep direct mode on `2222` working and can be reviewed on their own.

The decisions proposed for the open questions are posted as a comment on #268. They are also the reason the child issues below have the shape they do.

## Why

Every clone URL, `vole admin --remote` example, runner command, and CI job carries `:2222`, because Vole runs its own SSH listener beside sshd. The port is a deployment accident, not a requirement: sshd is already on 22 on nearly every machine that would run a forge.

The goal is one public SSH listener — the system sshd — with Vole's own listener left as the laptop, development, and "I do not want to touch my sshd" mode.

## Shape

```
client --ssh:22--> system sshd
                     | AuthorizedKeysCommand -> vole ssh-authorized-keys
                     | forced command        -> vole ssh-exec --session <token>
                     v
              vole ssh-exec (the `git` account; no data access)
                     | one framed request over a Unix socket
                     v
              vole serve (the only writer)
                     | the existing server/ssh handlers
                     v
              git-upload-pack / git-receive-pack / vole-admin / ...
```

## Work

- [ ] #{phase1}: extract a session abstraction so a verb can run outside an SSH channel
- [ ] #{phase2}: the session token store and the internal SSH commands
- [ ] #{phase3}: `vole serve` owns the front door — `ssh_listen`, the local request socket, and sshd's host key
- [ ] #{phase4}: package and deploy the front door
- [ ] #{phase5}: document the front door and the migration off `2222`

## Constraints that hold across all of them

- Direct mode stays the default and keeps working; front-door mode is opt-in per instance.
- `vole serve` stays the only process that writes the roster, repository state, and CI state. The runner verb therefore stays in-process, which is what keeps `runs.Store.Work()` waking an idle runner.
- `vole` stays `nologin`. The `git` account has no access to `/var/lib/vole`.
- No new database file: the token table lives in `instance.db`, so `config.Databases()` and the backup story do not grow a sixth file to forget.
- Nothing in this work changes the HTTP surface.

## Acceptance criteria

Taken from #268, and the definition of done for this issue when all five parts have landed:

- [ ] `git clone ssh://git@forge.example.com/demo.git` works with no port.
- [ ] `vole whoami`, `vole admin --remote ssh://git@forge.example.com`, `vole secret`, `vole change`, `vole run`, and `vole runner` work with no port.
- [ ] `ssh -p 22 git@forge.example.com` cannot get a shell.
- [ ] An unknown key, a retired account, and an expired run credential are refused by sshd before any Vole process runs.
- [ ] A job that acts as a bot verifies sshd's host key, not `data/ssh_host_ed25519_key`.
- [ ] Direct mode on `2222` still works when the front door is off.
- [ ] `sshd -t` accepts the shipped drop-in.
- [ ] A second clone of the same tree drives every verb identically over the front door and over the built-in listener (the equivalence test in #{phase3}).

## Notes

The verify run for #268 failed in `govulncheck` on a reachable standard-library finding, not on the document. That is a `main` problem: the first implementation branch should start from a green `main` rather than carrying a red check through a stack of reviews.

Related: #235 fixed the clone URL's host half. This changes the other half.
