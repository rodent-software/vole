# Vole

Vole is a self-hosted forge for Git repositories, issues, change requests, CI,
releases, large files, and static sites. One binary runs the server; one directory
holds its state.

## Your work travels with the repository

Vole stores source code on ordinary Git branches and collaboration history on a
branch named `vole`:

```text
main branch    Source code, tests, and workflow definitions
vole branch    Issues and comments
               Change requests, reviews, and approvals
               Release records
```

A clone includes both code and collaboration history. You can read issues and
reviews without connecting to the server, and Git records every change to them.

Accounts, permissions, CI results, and stored artifacts remain on the instance.
[Where data lives](architecture.md#where-data-lives) explains what a clone contains
and what an operator must back up.

Vole uses SSH keys for Git writes and remote administration. The web interface
uses passkeys for sign-in, while Git over HTTP provides anonymous reads for
public repositories.

## Current scope

Vole is an early preview used as the primary forge for Rodent Software. Use it at
your own risk and back up an instance before relying on it.

Vole is built for one team on one server. It does not provide federation,
multiple tenants, or horizontal scaling. [Architecture](architecture.md#scope)
describes the current boundaries.

## Start here

- **Try Vole:** follow [Install](install.md), then [Quickstart](quickstart.md) to
  create a repository, push a commit, and open an issue.
- **Run a team instance:** follow [Deploy a server](deploy/index.md), then
  [Back up an instance](operations.md#back-up-an-instance).
- **Work on Vole itself:** use `DEVELOPMENT.md` and `CONTRIBUTING.md` in the
  source repository.
