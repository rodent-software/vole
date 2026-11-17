---
author: keenan
created: 2026-11-17T20:27:28Z
reply_to: ""
---
Correction to decision 6 in my earlier comment on this request.

I said the `git` account's login shell "only has to make a bare `ssh git@host` fail… it has nothing to run". That is wrong, and it would have broken the front door on the first command.

sshd does not execute an `authorized_keys` `command="…"` directly. It runs the user's **login shell** with `-c <forced command>`, and the same is true of `ForceCommand`. So the shell is on the path of every front-door command, not just interactive ones: one that refuses everything refuses `git clone` too.

The corrected decision, implemented in #309:

- `vole ssh-shell` accepts exactly one shape — `<vole> ssh-exec --config <path> --session <token>`, the line `vole ssh-authorized-keys` printed — and `exec`s it directly. No shell in between, no command parsing beyond splitting on whitespace.
- Everything else is refused: an interactive session with no `-c`, a client-supplied command, a different binary, extra arguments, reordered flags.
- Because the shape is fixed, `ssh-authorized-keys` refuses a config path containing whitespace rather than quoting it into shell syntax. Generating one unquoted command is easier to review than parsing shell words correctly, and a path that cannot be expressed fails at mint time, in sshd's log, instead of at connect time.

The rest of the design is unaffected: the account still cannot get a shell, and the only thing it can run is the forced command that reaches `vole serve`.
