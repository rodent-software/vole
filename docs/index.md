# Overview

Vole is a self-hosted forge for teams that want to own their entire development
history without operating a collection of separate services. It combines Git
hosting, issues, change requests, CI, releases, large-file storage, and static
sites in one application.

Vole makes two choices that set it apart. Collaboration history lives in Git
alongside the code it discusses, and one static binary provides the server, CLI,
and CI runner. Your project's decisions remain as portable as its source, while
the forge stays one application to deploy rather than an integration project.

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
can execute CI jobs on a separate host; only that host needs a container
runtime. This gives you a complete forge without making you integrate and
operate a separate issue tracker, review service, CI controller, artifact store,
and site host.

## Cover the whole development workflow

Vole includes the functions a team needs from the first issue through
publication:

| Capability | What Vole provides |
|---|---|
| Git hosting | Public and private repositories, authenticated SSH writes, anonymous HTTP reads, repository browsing, and code search |
| [Issues](issues.md) | Labels, assignments, threaded comments, mentions, filters, and links to the changes that close them |
| [Change requests](change-requests.md) | Diffs, line comments, exact-commit approvals, protected branches, required checks, and combined-result testing |
| [Workflows](workflows.md) and [runners](runner.md) | Versioned YAML workflows, repository and schedule triggers, container jobs, services, caches, secrets, and artifacts |
| [Releases](releases.md) | Markdown notes, source archives, attached builds, and stable channel URLs |
| [Git LFS and locking](lfs.md) | Standard large-file storage and server-enforced locks for files that cannot be merged |
| [Static sites](sites.md) | Publishing from a branch, a local build directory, or CI to the repository's site host |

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
the exact proposed commit. A runner then executes the job in an OCI container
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

Follow the [Quickstart](quickstart.md) to create a local instance, push a
repository, and open an issue. Use [Deploy on Linux](deploy/linux.md) when you
are ready to run a team server, or browse the [CLI reference](cli.md) to see the
complete command surface.
