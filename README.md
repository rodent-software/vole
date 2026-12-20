![Three yellow-cheeked voles in a grassy landscape, from Audubon's Viviparous Quadrupeds of North America](docs/assets/vole-folio-header.webp)

*After J. W. Audubon, "Yellow-cheeked Meadow Mouse", Plate CXV of* The
Viviparous Quadrupeds of North America *(1847). Public domain, courtesy Missouri
Historical Society.*

# Vole

*The forge that lives in your Git repo.*

Vole is a self-hosted forge for teams that want to own their entire development
history without operating a collection of separate services. One static binary
provides Git hosting, issue tracking, change requests and review, CI, releases,
large-file storage, static sites, and Paca VM images.

Collaboration history lives in Git alongside the code it discusses, and the same
executable provides the server, CLI, and CI runner. Your project's decisions
remain as portable as its source, while the forge stays one application to
deploy rather than an integration project.

![A Vole change request for the markdown editor showing its description, merged status, review checks, changed files, and required CI result](docs/assets/screenshots/change-review.webp)

*Vole's own change #519, reviewed, checked, and merged on a Vole instance.*

## Your work stays with your repository

Vole stores source code on ordinary Git branches and collaboration history on a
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

## One binary, the whole workflow

SQLite is compiled into Vole, so the server does not need an external database,
cache, queue, or search service. Server state lives under a data directory you
can inspect and back up. A separate `vole runner` process executes CI jobs in
Paca VMs on another host; that host needs Paca and its guest assets, not a
container runtime.

- **Host and collaborate:** run public and private repositories, browse and
  search code, triage issues, and review diffs with general and line comments.
- **Control what lands:** require exact-commit approvals and trusted CI results
  on protected branches. When a merge is needed, Vole tests the combined result
  before landing it.
- **Automate:** define versioned YAML workflows for VM jobs, caches, secrets,
  and artifacts. Run the same workflows locally with `vole workflow run` or
  trigger them from repository events and schedules.
- **Publish:** distribute release notes, source archives, attached builds, and
  stable channel URLs; store large files with standard Git LFS and locking;
  publish Paca VM images; and publish static sites from a branch, local build,
  or CI.

![Diagram of one Vole binary serving Git hosting, issues, changes, CI queue, releases, images, LFS, sites, and search from one SQLite data directory, with a separate Vole runner host executing jobs in Paca VMs over SSH](docs/assets/diagrams/one-binary.webp)

*One binary serves the forge and records its state in one data directory; a separate runner executes repository jobs in Paca VMs and reports trusted checks over SSH.*

Use the browser for repository, review, and administration work, or use the CLI
from a clone and in scripts. Git and Git LFS clients keep their normal workflows.

## A look inside

![A Vole issue on its own repository with a label, an assignee, and a detailed Markdown description](docs/assets/screenshots/issue.webp)

*Issues carry labels, assignment, and Markdown discussion beside the code.*

![A completed verify workflow run showing the commit, runner environment, each job step, and its result](docs/assets/screenshots/run.webp)

*Workflow runs record the exact commit and runner environment, every step's log, required check results, and artifacts.*

![A Vole release page showing release notes, the stable channel, build contents, and attached artifacts](docs/assets/screenshots/release.webp)

*Releases pair Markdown notes and source archives with attached builds and stable channel URLs.*

## Identity and scope

SSH keys authenticate Git writes, remote administration, and CI runners.
Passkeys authenticate browser sessions. Both resolve to the same account, and
Vole applies the same roles and metadata validation to browser writes and Git
pushes. Git over HTTP provides anonymous reads for public repositories.

Vole is the primary forge for Rodent Software. It is built for one team on one
server, not for federation, multiple tenants, or horizontal scaling.

## Start here

Install a signed package on Linux, macOS, or Windows, or run the standalone
binary. The [Quickstart](https://vole.rodent.software/quickstart/) takes you
from an empty directory to a local forge with a pushed commit and an issue.

| I want to… | Read |
|---|---|
| Build Vole and create a first repository | [Getting started](https://vole.rodent.software/quickstart/) |
| Install Vole on a server | [Deploy on Linux](https://vole.rodent.software/deploy/linux/) |
| Use issues, reviews, CI, releases, images, LFS, or sites | [User documentation](https://vole.rodent.software/) |
| Look up a command or option | [CLI reference](https://vole.rodent.software/cli/) |
| Set up a development checkout | [Developing Vole](DEVELOPMENT.md) |
| Propose a change | [Contributing to Vole](CONTRIBUTING.md) |

## License

Vole source code is licensed under [Apache License 2.0](LICENSE). Vendored
browser assets are listed in [NOTICE](NOTICE).
