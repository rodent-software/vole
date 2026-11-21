---
author: keenan
created: 2026-11-21T20:15:19Z
reply_to: ""
---
One prerequisite belongs here rather than in the script: the installer's macOS branch should not gate on `git --version`. On a Mac without the command line tools, `/usr/bin/git` is a shim that offers to install them with a GUI dialog, which is the wrong thing for a `curl | sh` to trigger. A documentation line is the honest fix ("if `git --version` asks to install the command line tools, run `xcode-select --install`"), and the formula can `depends_on "git"` if it needs to be enforced. Leaving the check out of #357/#358 deliberately.
