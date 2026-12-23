# Vole

*The forge that lives in your Git repo.*

![A Vole product collage showing a change request diff with its changed files in front, an issue in the background, and a completed verify workflow run beside them](docs/assets/header.webp)

Vole is a self-hosted forge for teams that want to own their entire development
history without operating a collection of separate services. One static binary
provides Git hosting, issues, change requests and review, CI, releases,
large-file storage, static sites, and VM images for Paca, Rodent Software's VM
runtime. Vole is the primary forge for Rodent Software and is built for one team
on one server.

## Why Vole

- **Your project's history stays with your project.** Issues, reviews, and
  release records are Markdown files on a `vole` branch in the repository, so a
  clone carries both the code and the decisions behind it.
- **One binary, no service stack.** `vole serve` provides the web interface, Git
  access, collaboration, and storage from one static executable. SQLite is
  compiled in, so there is no external database, cache, queue, or search service
  to operate.
- **What you review is what lands.** Protected branches can require exact-commit
  approvals and trusted CI results. When a merge cannot fast-forward, Vole builds
  and tests the combined result before landing it, so what lands is the tree
  that passed.

**Get started:** [Install Vole](https://vole.rodent.software/install/) on Linux,
macOS, or Windows or pull the server image `ghcr.io/rodent-software/vole`, then
follow the [Quickstart](https://vole.rodent.software/quickstart/) from an empty
directory to a pushed commit and an issue. Ready for a server?
[Deploy on Linux](https://vole.rodent.software/deploy/linux/) covers signed
packages, systemd, and HTTPS; [Deploy in Docker](https://vole.rodent.software/deploy/docker/)
covers the container image.

## Your work stays with your repository

Source code stays on ordinary Git branches; collaboration history lives on a
branch named `vole`:

```text
main branch       Source code, tests, and workflow definitions
vole branch
├── issues/       Issues and their comments
├── changes/      Change requests, review comments, and approvals
└── releases/     Release records and attachment pointers
```

A clone includes both histories, so you can read issues and reviews offline,
inspect how a decision evolved with Git, and move the repository without leaving
its discussion behind. Accounts, permissions, CI records, file locks, and stored
objects remain on the instance.
[Instance data](https://vole.rodent.software/configuration/#instance-data)
explains the storage boundary and what to back up.

## Run a forge, not a stack of services

`vole serve` keeps its state in one data directory you can inspect and back up.
The same executable provides the repository CLI and `vole runner`. A runner
executes CI jobs in isolated Paca VMs on a separate host, so the forge server
never executes repository code. That host needs Paca and its guest assets; it
does not need a container runtime.

![Diagram of one Vole binary serving Git hosting, issues, changes, CI queue, releases, images, LFS, sites, and search from one SQLite data directory, with a separate Vole runner host executing jobs in Paca VMs over SSH](docs/assets/diagrams/one-binary.webp)

*One binary serves the forge and records its state in one data directory; a
separate runner executes repository jobs in Paca VMs and reports trusted checks
over SSH.*

Use the browser, the CLI from a clone, or ordinary Git and Git LFS clients.

## A look inside

![A merged change request in the Vole repository showing its Markdown description with lists and attachments, linked issues, required approvals, and a successful verify check](docs/assets/screenshots/change-review.webp)

*Vole's own change #519: review discussion, linked issues, required approvals,
and verify checks in one place.*

Full-resolution screenshots and walkthroughs live in the documentation:
[Issues](https://vole.rodent.software/issues/) ·
[Change requests](https://vole.rodent.software/change-requests/) ·
[Workflows](https://vole.rodent.software/workflows/) ·
[Releases](https://vole.rodent.software/releases/) ·
[Images](https://vole.rodent.software/images/).

## Identity and scope

SSH keys authenticate Git writes, remote administration, and CI runners.
Passkeys authenticate browser sessions. Both resolve to the same account, and
Vole applies the same roles and metadata validation to browser writes and Git
pushes. Public repositories allow anonymous reads over HTTP; there is no
password database.

Vole is deliberately not built for federation, multiple tenants, or horizontal
scaling.

## Start here

| I want to… | Read |
|---|---|
| Install Vole on Linux, macOS, or Windows | [Install Vole](https://vole.rodent.software/install/) |
| Create a first repository locally | [Quickstart](https://vole.rodent.software/quickstart/) |
| Deploy Vole on a server | [Deploy on Linux](https://vole.rodent.software/deploy/linux/) |
| Run the server in Docker | [Deploy in Docker](https://vole.rodent.software/deploy/docker/) |
| Use issues, reviews, CI, releases, images, LFS, or sites | [User documentation](https://vole.rodent.software/) |
| Look up a command or option | [CLI reference](https://vole.rodent.software/cli/) |
| Set up a development checkout | [Developing Vole](DEVELOPMENT.md) |
| Propose a change | [Contributing to Vole](CONTRIBUTING.md) |

## License

Vole source code is licensed under [Apache License 2.0](LICENSE). Vendored
browser assets are listed in [NOTICE](NOTICE).
