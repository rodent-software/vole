# Open source projects

Use Vole to host a public project where anyone can read the code, file issues,
open change requests, and download releases, while maintainers keep control of
what runs and what lands. This guide takes an instance from public registration
to a protected `main` branch, reviewed contributions, CI, releases, and a docs
site.

The examples use `forge.example.com` and a repository named `demo`. Replace them
with your names. Commands that change access or repository policy run from your
workstation with an instance-admin key and name the instance's SSH URL directly.

## 1. Configure the instance for public visitors

Deploy Vole with HTTPS first; [Deploy on Linux](../deploy/linux.md) covers the
service, certificates, and firewall. Start from a configuration like this:

```toml
public_url = "https://forge.example.com"
https_addr = ":443"
http_addr  = ":80"
acme_email = "admin@example.com"

# Anyone may register a browser account and add an SSH key.
open_registration = true
open_registration_role = "contributor"

# Optional: publish repository sites at <repo>.pages.example.net.
pages_domain = "pages.example.net"
pages_ref = "pages"

# Anonymous reads stay available; bound them for a public instance.
git_http = true
git_http_max_concurrent = 16
git_http_max_per_client = 8
git_http_timeout_seconds = 600
```

Restart Vole after changing `vole.toml`. Then point a wildcard DNS record such as
`*.pages.example.net` at the instance if you enabled sites.

What these settings mean:

- `public_url` gives Vole the HTTPS origin it needs for passkey sign-in, clone
  links, release links, and Go import paths.
- `open_registration` lets a visitor create an account with a passkey.
  `open_registration_role = "contributor"` lets that account discuss, push its
  own contributor branches, and open change requests in **public** repositories.
  It grants no access to private repositories and cannot grant `runner`,
  `maintainer`, or `admin`. Registration has no email verification; expect to
  moderate accounts and retire abusive ones.
- `git_http` keeps anonymous clone and fetch available over HTTPS. Pushes and
  LFS locks always use SSH.
- Resource limits are worth setting before a project gets popular. See
  [Set resource limits](../configuration.md#set-resource-limits) and
  [Anonymous read limits](../configuration.md#anonymous-read-limits).

You can also let contributors sign up with `open_registration_role = "reader"`
and raise individuals to `contributor` later. An instance admin can still create
an account and send a one-time passkey enrollment link with
`vole admin --remote ssh://git@forge.example.com:2222 account invite <name>`.

## 2. Create a public repository

Create the repository with public visibility and make your maintainer account a
repository admin:

```sh
vole admin --remote ssh://git@forge.example.com:2222 repo create demo --visibility public --description "A small example project"
vole admin --remote ssh://git@forge.example.com:2222 acl set-role demo you admin
vole admin --remote ssh://git@forge.example.com:2222 acl show demo
```

A public repository has default role `reader`, so anonymous visitors can browse
the web pages, clone and fetch over HTTPS, use search, and read public releases.
For an existing private repository, publish it with:

```sh
vole admin --remote ssh://git@forge.example.com:2222 acl set-default-role demo reader
```

The default branch is `main`. A repository admin can change the description,
default branch, or visibility under **Settings → General**. Clone over SSH for
your first push, then add the project files and workflows:

```sh
git clone ssh://git@forge.example.com:2222/demo.git
cd demo
git switch -c main
# Add README.md, LICENSE, and .gitignore.
git add .
git commit -m "Start the project"
git push -u origin main
```

Anonymous visitors clone the same repository over HTTPS:

```sh
git clone https://forge.example.com/demo.git
```

## 3. Protect `main` and configure review

Protect the main branch, require one approval from another maintainer, require
trusted CI results, and require a linked issue for new change requests:

```sh
vole admin --remote ssh://git@forge.example.com:2222 acl protect add demo refs/heads/main
vole admin --remote ssh://git@forge.example.com:2222 acl set-approvals demo 1
vole admin --remote ssh://git@forge.example.com:2222 acl checks enable demo
vole admin --remote ssh://git@forge.example.com:2222 acl require-issues enable demo
vole admin --remote ssh://git@forge.example.com:2222 acl protect list demo
```

An approval names the exact base and head commits. Pushing another commit needs
a fresh approval and fresh CI results, and an author cannot approve their own
request. If `main` moves so the reviewed branch can no longer fast-forward, Vole
builds and tests the combined merge result before landing it. Only results from
an account with the `runner` role, a maintainer, or an admin count as required
checks.

## 4. Add CI and a runner

Create a dedicated bot account for the runner and grant it the `runner` role on
`demo`:

```sh
vole admin --remote ssh://git@forge.example.com:2222 account create ci-runner-1 --bot --key ci-runner-1.pub
vole admin --remote ssh://git@forge.example.com:2222 acl set-role demo ci-runner-1 runner
```

Start a runner on a separate machine with Paca and its guest assets installed;
[Set up a runner on Linux](../deploy/linux.md#set-up-a-runner-on-linux) and
[Runners](../runner.md) cover the host setup. A typical Linux runner is:

```sh
vole runner --remote ssh://git@forge.example.com:2222 \
  --network bridge --memory 4G --cpus 2 \
  --known-hosts ~/.ssh/known_hosts --guest linux/amd64
```

Add a workflow that verifies every branch, including contributor branches:

```yaml
# .vole/workflows/verify.yaml
version: 1
name: Verify
description: Test every branch before it can land.
on:
  push:
    branches: ["*"]
jobs:
  test:
    name: Unit tests
    guest: linux-amd64
    image: ssh://git@rodent.software/paca.git/images/golang:1.27.4-bookworm-amd64@sha256:fa0aafc74e89bb9effb1de459f0a1c72636b255a30d3522591643f47154ef52a
    network: bridge
    env:
      GOCACHE: /cache/go-build
      GOMODCACHE: /cache/go-mod
    steps:
      - name: test
        run: go test ./...
```

Using the repository's own language and toolchain image is the normal change;
these examples are a Go project because that is what the pinned base image
carries. A tag-triggered release workflow is separate, because a job with
`release: true` must run for an annotated tag. Commit and push the workflow
after creating it.

Validate locally and, when Paca is available on your workstation, run the same
job in its VM before pushing:

```sh
vole workflow check
vole workflow run verify
```

`branches: ["*"]` matches shared branches and contributor branches. The lone `*`
is special: it also matches branch names containing `/`, so it covers
`contrib/<account>/<branch>`. Pushes to the internal `vole` and `paca` branches
never run workflows.

## 5. Walk through the contributor loop

### A contributor registers and adds a key

With open registration enabled, a new contributor opens
`https://forge.example.com/-/register`, chooses an account name, and sees what
the configured registration role allows before creating a passkey. If
registration is closed, an admin creates the account and sends the enrollment
link.

After registration, the welcome page prompts them to add an SSH key. They open
**Account → Security → Add credential → Public SSH key** and paste the public
half of the key they will push with (`~/.ssh/id_ed25519.pub`). Both credentials
act as the same account: the browser session authenticates work in the web
interface, while the SSH key authenticates Git over SSH and the `vole` CLI,
including issues, comments, reviews, and approvals when the account's role allows
them.

To sign in on a machine where the passkey is not synced, create a one-time link
from **Account → Security → Add credential → Device link** or run
`vole passkey enroll` using the SSH key, scan its QR code or open the link on the
new machine. An admin-issued enrollment link remains the fallback when neither
credential is reachable.

### A contributor proposes a change

A contributor cannot push a shared branch. Their writable namespace is
`refs/heads/contrib/<account>/`:

```sh
git clone ssh://git@forge.example.com:2222/demo.git
cd demo
git switch -c fix-search
# Edit and test.
git add .
git commit -m "Handle an empty search index"
git push -u origin HEAD:refs/heads/contrib/alice/fix-search
```

They can file and discuss issues, open a change request from that branch, and
manage the items they wrote, from the browser or the CLI:

```sh
vole issue new --title "Search returns no results" \
  -m "An exact search returns an empty page."
vole change new --title "Handle an empty search index" \
  --base main --head contrib/alice/fix-search \
  --closes 1 -m "Fix the empty-index path and add a regression test."
```

Contributor writes are limited to the account's own work. A contributor can
comment, open issues, open change requests for branches it may push, and close or
edit its own items. It can upload Git LFS objects and take locks for its
contributor branches, within the repository's quotas. It cannot triage another
account's issue, approve, push a shared branch, or publish artifacts.

### A maintainer reviews and allows CI

Contributor pushes do not start CI automatically. On the change request, a
maintainer reviews the proposed workflow and image changes and chooses **Allow
CI** for that exact commit. Allowing a run executes the proposed workflow and
image definitions and delivers the repository secrets those jobs declare, so
review `.vole/workflows/` and `.vole/images/` before allowing it. Every new
commit waits for another decision.

A maintainer who is not the author approves the displayed head, and either
approves then merges or uses **Merge when ready**:

```sh
vole change show 2
vole change approve 2
vole change merge <request-ulid>
```

Use the full request ULID for server-side operations such as `change merge`; the
`#2` number is the convenient human reference. Landing closes linked issues.
When the request is ready to merge but `main` has moved, Vole tests the combined
result first; a failure blocks landing and a passing combined result lands the
tested tree.

## 6. Publish releases

A release pairs an annotated tag with Markdown notes and downloadable files.
Create it from a clone as a maintainer:

```sh
vole release create v1.0.0 -F notes.md
git push --follow-tags
vole release attach v1.0.0 dist/*
vole release channel set stable v1.0.0 -m "Recommended release"
```

Or automate the build from a tag workflow. Replace `release-toolchain` with the
Pacafile name for your build image:

```yaml
# .vole/workflows/release.yaml
version: 1
name: Release
description: Build and attach the release for an annotated version tag.
on:
  push:
    tags: ["v*"]
jobs:
  release:
    guest: linux-amd64
    image-file: release-toolchain
    network: bridge
    steps:
      - name: build
        run: make dist
    artifacts:
      - path: dist/*
        release: true
```

An annotated tag carries the release notes; a lightweight tag has no tagger or
message and cannot carry attached files. A release source archive contains the
stored LFS contents, not pointer files, and downloads support conditional
requests and byte ranges. Moving `stable` to a newer release keeps the same
stable URL:

```text
https://forge.example.com/demo/channels/stable/vole-linux-amd64
```

A release named by a channel is frozen until the channel moves, and a public
release is readable without signing in. Private repositories return `404` for
anonymous release URLs. See [Releases](../releases.md) for channels, editing, and
attachment rules.

## 7. Publish a documentation site

Sites use `<repo>.<pages_domain>` and only public repositories have public sites.
With `pages_domain = "pages.example.net"` and `pages_ref = "pages"`, a workflow
can publish a built site from `main`. Replace `docs` with the Pacafile name for
your documentation build image:

```yaml
# .vole/workflows/docs.yaml
version: 1
name: Docs
description: Build and publish the public documentation site.
on:
  push:
    branches: [main]
jobs:
  docs:
    guest: linux-amd64
    image-file: docs
    network: bridge
    steps:
      - name: build
        run: ./scripts/build-docs.sh
    pages:
      path: site
```

Only one job in a workflow may declare `pages`, and Vole refuses to deploy an
older run after the branch has moved, preventing a rollback. A maintainer or
runner can also deploy a directory directly:

```sh
vole pages deploy site
vole pages status
```

The site is served at `https://demo.pages.example.net/`. Use a separate
registrable domain for sites, as [Sites](../sites.md#same-site-risk) explains;
author-controlled pages should not share the forge's cookie domain.

## 8. Operate the public instance

- **Backups:** repository Git data and the `vole` metadata branch live in the
  repositories. Accounts, CI records, locks, release channels, secrets, and LFS
  objects live in the data directory. Follow
  [Back up an instance](../backup-and-restore.md#back-up-an-instance).
- **Moderation:** registration has no email verification. Use
  `contributor_writes_per_hour` to bound browser writes, retire abusive accounts,
  and keep an eye on `data/audit.log`.
- **Security reports:** do not ask reporters to publish unfixed vulnerabilities
  in the issue tracker. State a private contact channel in your `SECURITY.md` or
  use a private repository for advisory work; Vole has no separate private
  vulnerability-reporting form.
- **Public content:** public repositories expose their pages, issues, change
  requests, releases, and locks to anonymous readers. Check the repository's
  visibility before mirroring private work into it.

## Next

- [Issues](../issues.md) and [Change requests](../change-requests.md) — the
  contributor and review workflow in detail.
- [Workflows](../workflows.md) and [Runners](../runner.md) — CI definitions,
  secrets, artifacts, and runner trust.
- [Releases](../releases.md) and [Sites](../sites.md) — distribution and hosted
  documentation.
