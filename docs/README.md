# Vole documentation

Vole is a small but mighty software forge that lives in your Git repo. It is for
developers and small teams who want their project to keep working even when
someone else's cloud does not.

New to Vole? Start with [Getting started](getting-started.md). It takes you from a
source checkout to a repository you can clone.

After that, pick the page that matches what you want to do.

## Everyday use

| Page | What it helps you do |
|---|---|
| [Getting started](getting-started.md) | Build Vole, create an account, and make your first repository |
| [Issues](issues.md) | Track bugs and tasks, comment on them, and edit them |
| [Change requests](change-requests.md) | Ask for a change to be reviewed, approved, and merged |
| [Workflows](workflows.md) | Add workflows, define jobs, and publish artifacts |
| [Runners](runner.md) | Start a machine, execute jobs, and report results |
| [LFS](lfs.md) | Store large files and lock files that Git cannot merge |
| [Releases](releases.md) | Publish a release with notes, source archives, and binaries |
| [Sites](sites.md) | Serve a repository branch as a website |

## Reference

| Page | What it helps you do |
|---|---|
| [Workflow reference](reference/workflow-reference.md) | Look up every workflow field, limit, and default |
| [Image reference](reference/image-reference.md) | Look up every `.vole/images` field, limit, and default |

## Running an instance

| Page | What it helps you do |
|---|---|
| [Configuration](configuration.md) | Change addresses, limits, and site settings |
| [Users and access](users-and-access.md) | Add people, manage SSH keys, and set permissions |
| [Operations](operations.md) | Back up, recover, and clean up an instance |
| [Packages](packaging.md) | Build, install, and upgrade a `.deb` or `.rpm` |
| [CLI reference](cli.md) | Look up a command or option |

## Design

[Architecture](architecture.md) explains how trust, storage, and the code are
organized.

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
