---
author: keenan
created: 2026-10-27T01:09:02Z
reply_to: ""
---
Update on the CI note in my previous comment: a runner is now running against this
instance, and the change request's check is green.

Run `01M5XDWGWJME4EHHR8XPKPQ15T` (attempt 2) succeeded on `536f08b` in
`file:verify` via docker. The run log shows the new step doing its job:

```
--- govulncheck
No vulnerabilities found.
Your code is affected by 0 vulnerabilities.
```

The runner is a systemd *user* unit here (`vole-runner.service`), alongside the
existing `vole.service`, with `loginctl enable-linger` so it starts with the
machine rather than with a login session. One thing worth recording, because it
cost an hour and looks like a runner bug:

**`PrivateTmp=yes` cannot be used in a user unit for this.** On this system a
private `/tmp` in a user unit is backed by a user namespace that maps only the
user's uid, so every root-owned file reads back as `65534:nobody`. OpenSSH then
refuses `/etc/ssh/ssh_config.d/*.conf` with `Bad owner or permissions`, and the
runner — whose entire control channel is `ssh` — exits 1 with no message of its
own. The unit needs `NoNewPrivileges=true` and no `PrivateTmp=`.
