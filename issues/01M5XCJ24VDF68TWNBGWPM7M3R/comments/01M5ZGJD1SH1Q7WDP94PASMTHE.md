---
author: keenan
created: 2026-10-27T20:24:32Z
reply_to: ""
---
Upgrade note found by actually upgrading a local instance: a config with
`dev_login` and no `dev_only` now refuses to start (as designed), and the first
version of the error did not say which file to edit — it arrives through a
systemd journal, so "invalid configuration" alone leaves the operator guessing.

Both are fixed on the change request closing this issue: `server.New` prefixes
the config path (or "built-in defaults"), and the `dev_login` refusal names the
line to add. `docs/configuration.md` now says that a config predating `dev_only`
has to add it, so the upgrade reads as one refused start rather than a browser
that silently stops signing in.
