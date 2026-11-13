# Vole

Vole is a self-hosted forge. One binary provides Git hosting,
issue tracking, change requests and review, CI, releases, large-file storage,
and static sites.

## Your work stays with your repository

Vole stores source code on ordinary Git branches and collaboration history on a
branch named `vole`:

```text
main branch    Source code, tests, and workflow definitions
vole branch    Issues and comments
               Change requests, reviews, and approvals
               Release records
```

A clone includes that history, so you can read issues and reviews without
connecting to the server. Accounts, permissions, CI records, and stored
artifacts remain on the instance. [Architecture](docs/architecture.md#where-data-lives)
explains the storage model and what to back up.

Vole uses SSH keys for Git writes and remote administration. The web interface
uses passkeys for sign-in, and Git over HTTP provides anonymous reads for public
repositories.

## Project status and scope

Vole is an early preview used as the primary forge for Rodent Software. Use it
at your own risk and back up an instance before relying on it.

Vole is built for one team on one server. It does not provide federation,
multiple tenants, or horizontal scaling. See
[Architecture § Scope](docs/architecture.md#scope) for the current boundaries.

## Start here

| I want to… | Read |
|---|---|
| Build Vole and create a first repository | [Getting started](docs/quickstart.md) |
| Install Vole on a server | [Deploying Vole](docs/deploy/index.md) |
| Use issues, reviews, CI, releases, LFS, or sites | [User documentation](docs/index.md) |
| Look up a command or option | [CLI reference](docs/cli.md) |
| Set up a development checkout | [Developing Vole](DEVELOPMENT.md) |
| Propose a change | [Contributing to Vole](CONTRIBUTING.md) |

## License

Vole source code is licensed under [Apache License 2.0](LICENSE). Vendored
browser assets are listed in [NOTICE](NOTICE).
