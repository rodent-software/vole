# Vole documentation

Vole is a forge that lives in your Git repo. It is for developers and small
teams who want their repository to keep working even when someone else's cloud
does not.

New to Vole? Start with [Getting started](getting-started.md). It takes you from a
source checkout to a repository you can clone.

After that, pick the page that matches what you want to do.

## Everyday use

| Page | What it helps you do |
|---|---|
| [Getting started](getting-started.md) | Build Vole, create an account, and make your first repository |
| [Issues](issues.md) | Track bugs and tasks, comment on them, and edit them |
| [Change requests](change-requests.md) | Ask for a change request to be reviewed, approved, and merged |
| [Workflows](workflows.md) | Add workflows, define jobs, and publish artifacts |
| [Runners](runner.md) | Start a machine, execute jobs, and report results |
| [LFS](lfs.md) | Store large files and lock files that Git cannot merge |
| [Releases](releases.md) | Publish a release with notes, source archives, and binaries |
| [Sites](sites.md) | Serve a repository branch as a website |
| [Go modules](go-modules.md) | Import a public repository with `go get`, with no vanity service in front of the forge |

## Reference

| Page | What it helps you do |
|---|---|
| [Workflow reference](reference/workflow-reference.md) | Look up every workflow field, limit, and default |
| [Image reference](reference/image-reference.md) | Look up every `.vole/images` field, limit, and default |

## Running an instance

| Page | What it helps you do |
|---|---|
| [Deploying](deploy/README.md) | Put an instance on a server with a first-boot file |
| [Configuration](configuration.md) | Change addresses, limits, and site settings |
| [Accounts and access](accounts-and-access.md) | Add accounts, manage SSH keys, and set permissions |
| [Operations](operations.md) | Back up, recover, and clean up an instance |
| [Load testing](load-testing.md) | Measure throughput and latency on a real instance |
| [Packages](packaging.md) | Build, install, and upgrade a `.deb` or `.rpm` |
| [CLI reference](cli.md) | Look up a command or option |

## Design

[Architecture](architecture.md) explains how trust, storage, and the code are
organized.

## Terminology

Use one word for each concept, in the interface and the guides:

- **account**: the identity that owns keys, passkeys, sessions, and roles. The CLI
  spells its commands `vole admin account ...`; `vole admin user ...` remains as
  an alias. The database file is `data/users.db`; in prose it is still an account.
- **repository**: the Git repository and what belongs to it. The CLI uses `repo`,
  URLs use `/<name>`, and the forge's own pages live under `/-/`; do not call it a
  project.
- **change request**: a proposed branch reviewed before landing. The CLI uses
  `change` and the route is `/changes`.
- **enrollment link**: the one-time link that lets someone register a passkey and
  sign in. The CLI command is `vole admin account invite`, and some code calls it
  an invite.
- **instance admin**: the instance-wide `admin` role. Say "instance admin", not
  "administrator", when that is what you mean.
- **sign in** / **sign out**: the browser action. `login` and `logout` remain in
  routes, setting names, and code.

The `data/users.db` filename and the `user` command aliases keep their
historical spellings; everything the interface and documentation say uses the
words above.

## A few conventions

- Examples assume `vole` is on your `PATH`, or that you are running `./vole` from
  the repository root.
- Use `--remote <name>` when a clone has more than one remote. The default is
  `origin`.
- Commands accept options in the same styles Git does: `--long value`,
  `--long=value`, `-o value`, `-ovalue`, repeated options, and `--` to stop
  option parsing.
- Commands that write data need a Git remote. Read-only commands such as
  `vole issue list` work from a clone without network access.
