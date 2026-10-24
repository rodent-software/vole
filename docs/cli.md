# CLI reference

The command line is Vole's admin interface. That is deliberate: if you can run
Vole on the machine, you are the operator. There is no separate admin panel to
secure or keep in sync.

Run `vole help` for the built-in summary. If you make a usage mistake, Vole exits
with code `129`, just like Git.

## Common options

| Option | Used by | Meaning |
|---|---|---|
| `--config <path>` | Commands that read local settings | Use a different `vole.toml` (default `vole.toml`) |
| `--remote <name>` | Issue, request, release, and pages commands | Git remote that points at the instance (default `origin`) |
| `--no-push` | `issue`, `request` | Commit locally without pushing |
| `--dir <path>` | `init`, `workflow`, `runner` | Working or checkout directory |
| `--branch <name>` | `pages` | Site branch (default `pages`) |
| `--format <fmt>` | `issue list` | Output fields such as `%(id)` and `%(title)` |
| `-h`, `--help` | All | Print usage |

Options follow Git's conventions: `--long value`, `--long=value`, `-o value`,
`-ovalue`, repeated options, and `--` to end option parsing. Options may appear
before or after arguments.

## Instance

```sh
vole init [--dir <path>]
vole serve [--config <path>] [--log debug]
vole version
```

## Users

```sh
vole user create <name>
vole user add-key --key <file|-> <name|id>
vole user rm-key <name|id> <fingerprint>
vole user rename <name|id> <new-name>
vole user retire <name|id>
vole user list
vole user backup <path>
vole whoami [--id] [--remote <name>]
```

See [Users and access](users-and-access.md).

## Repositories

```sh
vole repo create --owner <user> <name> [--description <text>]
vole repo list
vole repo rename <old> <new>
vole repo delete <name>
```

New repositories are private. The owner becomes the first admin.

## Access

```sh
vole acl show <repo>
vole acl set <repo> <user> <none|read|write|admin>
vole acl default <repo> <none|read|write|admin>
vole acl protect <repo> <ref-pattern>...
vole acl approvals <repo> <n>
vole acl checks <repo> <on|off>
vole acl runners <repo> [<user>...] [--add <user> | --remove <user> | --clear]
```

See [Users and access](users-and-access.md) and [CI](ci.md).

## Issues

```sh
vole issue new --title <title> [-m <text> | -F <file>] [-l <label>]... [-a <user>]...
vole issue comment <id> [-m <text> | -F <file>]
vole issue edit-comment <id> <comment-id> [-m <text> | -F <file>]
vole issue rm-comment <id> <comment-id>
vole issue edit <id> [--title <title>] [-m <text> | -F <file>] [-l <label>]... [-a <user>]... [--unassign <user>]...
vole issue assign <id> <user>...
vole issue unassign <id> <user>...
vole issue close <id>
vole issue reopen <id>
vole issue list [--state open|closed|all] [-l <label>]... [--assignee <user>]... [--format <fmt>]
vole issue show <id>
```

Ids and comment ids accept a unique prefix. See [Issues](issues.md).

## Change requests

```sh
vole request new --title <title> --base <branch> [--head <rev>] [-m <text> | -F <file>]
vole request list [--state open|closed]
vole request show <id>
vole request comment <id> [-m <text> | -F <file>] [--path <file> --line <n> [--side new|old]]
vole request edit-comment <id> <comment-id> [-m <text> | -F <file>]
vole request rm-comment <id> <comment-id>
vole request update <id> --head <rev>
vole request approve <id> [--as <user>]
vole request close <id>
vole request reopen <id>
```

`request` also accepts `requests` and `cr` as aliases. An approval is only accepted
from the account it names. See [Change requests](change-requests.md).

## Releases

```sh
vole release create <tag> (-m <text> | -F <file|->)
vole release attach <tag> <file>... [--remote <name>]
```

`create` writes the annotated tag in the current repository; push it with
`git push --follow-tags`. See [Releases](releases.md).

## Pages

```sh
vole pages deploy [<dir>] [--branch <name>] [-m <text>] [--dry-run] [--remote <name>]
vole pages status [--branch <name>] [--remote <name>]
vole pages unpublish [--branch <name>] [--remote <name>]
```

See [Sites](sites.md).

## CI

```sh
vole runner --remote <ssh-url> [--once] [--dir <path>] [--repos <name>]... [--label <name>]...
vole workflow check [--dir <path>]
vole workflow list [--dir <path>]
```

See [CI](ci.md).

## Maintenance

```sh
vole gc [--dry-run] [--grace <duration>]
vole index rebuild
```

See [Operations](operations.md).

## Internal

`vole hook pre-receive|post-receive` is installed in repositories by Vole. It is
not intended to be run by hand.
