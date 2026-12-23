# Overview

*The forge that lives in your Git repo.*

Vole is a self-hosted forge for teams that want to own their entire development
history without operating a collection of separate services. It combines Git
hosting, issues, change requests, CI, releases, large-file storage, static
sites, and Paca VM images in one application.

Vole makes two choices that set it apart. Collaboration history lives in Git
alongside the code it discusses, and one static binary provides the server, CLI,
and CI runner. Your project's decisions remain as portable as its source, while
the forge stays one application to deploy rather than an integration project.

<figure class="doc-figure">
  <a href="assets/screenshots/change-files.webp" target="_blank" rel="noopener"><img src="assets/screenshots/change-files.webp" alt="The Files view of a Vole change request: a changed-file tree beside a syntax-highlighted diff, with repository tabs for Code, Issues, Changes, Releases, Images, and Runs across the top."></a>
  <figcaption>Vole's own change #519 in review: changed files and their diff, with the rest of the repository one tab away.</figcaption>
</figure>

## Keep the project's history with the project

A hosted forge keeps issues, reviews, and releases in its own service. Vole
stores them as files on a branch named `vole` in the repository itself:

```text
main branch       Source code, tests, and workflow definitions
vole branch
├── issues/       Issues and their comments
├── changes/      Change requests, review comments, and approvals
└── releases/     Release records and attachment pointers
```

<figure class="doc-figure">
  <a href="assets/diagrams/collaboration-model.webp" target="_blank" rel="noopener"><img src="assets/diagrams/collaboration-model.webp" alt="Diagram: a Git repository has main and vole branches; git clone copies both histories, while accounts, CI records, locks, and stored bytes stay in the instance's data directory."></a>
  <figcaption>A clone carries both histories; accounts, CI records, locks, and stored bytes stay in the instance data directory.</figcaption>
</figure>

A clone includes both histories. You can read issues and reviews offline,
inspect how a decision evolved with Git, and move the repository without leaving
its discussion behind. The records are Markdown files with Git history, not rows
that only the forge's database can interpret.

Instance-owned state stays on the instance: accounts, permissions, CI records,
file locks, and the bytes behind LFS objects and release attachments.
[Instance data](configuration.md#instance-data) draws that boundary and explains
what a backup must include.

## Run a forge, not a stack of services

`vole serve` provides the web interface, Git access, collaboration, CI queue,
and storage. SQLite is compiled into the binary, so Vole does not need an
external database, cache, queue, or search service. Server state lives under a
data directory you can inspect and back up.

The same executable also provides the repository CLI and `vole runner`. A runner
executes CI jobs in Paca VMs on a separate host; that host needs Paca and its
guest assets, not a container runtime. This gives you a complete forge without
making you integrate and operate a separate issue tracker, review service, CI
controller, artifact store, and site host.

<figure class="doc-figure">
  <a href="assets/diagrams/one-binary.webp" target="_blank" rel="noopener"><img src="assets/diagrams/one-binary.webp" alt="Diagram: vole serve provides Git hosting, issues, changes, CI queue, releases, images, LFS, sites, and search from one SQLite data directory; a separate vole runner executes jobs in Paca VMs and reports checks over SSH."></a>
  <figcaption>One binary serves the forge; a separate runner executes repository jobs in Paca VMs and reports checks back over SSH.</figcaption>
</figure>

## Cover the whole development workflow

Vole includes the functions a team needs from the first issue through
publication:

| Capability | What Vole provides |
|---|---|
| Git hosting | Public and private repositories, authenticated SSH writes, anonymous HTTP reads, repository browsing, and code search |
| [Issues](issues.md) | Labels, assignments, threaded comments, mentions, filters, and links to the changes that close them |
| [Change requests](change-requests.md) | Diffs, line comments, exact-commit approvals, protected branches, required checks, and combined-result testing |
| [Workflows](workflows.md) and [runners](runner.md) | Versioned YAML workflows, repository and schedule triggers, Paca VM jobs, caches, secrets, and artifacts |
| [Releases](releases.md) | Markdown notes, source archives, attached builds, and stable channel URLs |
| [Images](images.md) | Paca VM images on a repository's `paca` branch, with tags, digests, platforms, and pull references |
| [Git LFS and locking](lfs.md) | Standard large-file storage and server-enforced locks for files that cannot be merged |
| [Static sites](sites.md) | Publishing from a branch, a local build directory, or CI to the repository's site host |

<figure class="doc-figure">
  <a href="assets/screenshots/issue.webp" target="_blank" rel="noopener"><img src="assets/screenshots/issue.webp" alt="An issue in Vole's own repository with its label, assignee, and detailed Markdown description."></a>
  <figcaption>Issues keep labels, assignment, and Markdown discussion beside the code.</figcaption>
</figure>

Use the browser for repository, review, and administration work, or use the CLI
from a clone and in scripts. Git and Git LFS clients keep their normal workflows;
Vole adds the collaboration and automation around them.

## Land what you reviewed

Vole connects review and CI instead of treating them as unrelated integrations.
An approval names the exact base and proposed head. A new head needs fresh
approval and checks, and Vole refuses self-approval. Protected branches can
require both maintainer approvals and trusted CI results before they move.

If the base branch advances and the reviewed head can no longer fast-forward,
Vole builds and tests the combined result. The merge lands only after the tree
you would actually publish passes, not merely after the proposed branch passes
on an older base.

Contributor branches add another boundary: CI waits for a maintainer to allow
the exact proposed commit. A runner then executes the job in a Paca VM
and reports the result over its authenticated SSH connection. The forge server
does not execute repository code.

You can also run a workflow before pushing it. `vole workflow run` executes the
job in the image named by the repository's workflow and mounts your working
tree, including uncommitted changes. The same definition can then run on a
runner in response to pushes, tags, collaboration events, schedules, or manual
requests.

## Apply one identity and one set of rules

SSH keys authenticate Git writes, remote administration, and CI runners.
Passkeys authenticate browser sessions. Both resolve to the same account, so
roles, approvals, and audit records do not change meaning with the transport.
Vole has no password database to reset or leak.

Repository roles separate readers, contributors, runners, maintainers, and
admins. Contributors work in their own branch namespaces, while browser writes
and Git pushes pass through the same metadata validation. Vole records accepted
privileged changes in `data/audit.log`.

## Start

Install a signed package for Linux, macOS, or Windows, or pull the server image
`ghcr.io/rodent-software/vole`, then follow the [Quickstart](quickstart.md) to
create a local instance, push a repository, and open an issue. Use
[Deploy on Linux](deploy/linux.md) or [Deploy in Docker](deploy/docker.md) when
you are ready to run a team server, or browse the [CLI reference](cli.md) to see
the complete command surface.

For a complete configuration walkthrough matched to how you work, see the use
case guides:

- [Private teams](guides/private-teams.md) — private repositories, accounts and
  roles, review policy, CI, deployment secrets, releases, and recovery.
- [Open source projects](guides/open-source.md) — public registration,
  contributor branches, review, CI, releases, and a docs site.
- [Game development](guides/game-development.md) — Git LFS, locking, Godot,
  Unity, and Unreal builds, previews, and release channels.
- [Software factory](guides/software-factory.md) — bot accounts, per-run
  credentials, event-driven agent workflows, gates, and release stages.
