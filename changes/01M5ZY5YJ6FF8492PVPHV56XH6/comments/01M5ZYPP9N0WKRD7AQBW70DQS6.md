---
author: keenan
created: 2026-10-28T00:31:32Z
reply_to: ""
---
Amended on the branch (head e5542ac): the write budget now applies **only below the maintain role**.

Maintainers and admins are trusted roles — they can already change these rules, push shared branches and run the instance — so a write budget would slow their work without bounding anybody who could not do worse. `beginWrite` checks the account's *effective* role on the repository, so an instance-wide maintainer on a public repository is exempt for the same reason a repository maintainer is.

The setting is renamed to match what it does: `contributor_writes_per_hour` (default 300), documented as applying to the untrusted `contribute` role. Read-only accounts are still budgeted, since they are below maintain too, though they cannot write in the first place.

This supersedes the 'Account write budget' paragraph and the configuration row in the description above. Repository quotas are unchanged and still apply to every role: they bound a repository, not a person.
