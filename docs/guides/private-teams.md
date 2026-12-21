# Private teams

Use Vole as the private forge for one team or company: private repositories,
passkey browser sign-in, SSH keys for Git, explicit repository roles, reviewed
changes, CI, deployment secrets, internal releases, backups, and an audit trail.
This guide starts from a deployed instance and takes a team through account
setup, repository policy, CI, and day-to-day operation.

The examples use `forge.example.com` and a repository named `platform`. Replace
them with your names. Admin commands name the instance's SSH URL directly and
run from your workstation with an instance-admin key.

## 1. Configure the instance for a private team

Deploy the server first with [Deploy on Linux](../deploy/linux.md); the package
and service setup handle HTTPS, the data directory, and the systemd sandbox.
Keep the default private posture:

```toml
data_dir = "/var/lib/vole/data"
http_addr = ":80"
https_addr = ":443"
public_url = "https://forge.example.com"
acme_email = "admin@example.com"
ssh_addr = "0.0.0.0:2222"

# Leave this off. Accounts are created by an admin and invited.
open_registration = false

# Optional: remove the anonymous HTTP transport entirely. Private
# repositories are already hidden from anonymous readers, and SSH remains
# available for Git.
git_http = false

# Show the team a home-page introduction and shared styling.
instance_name = "Example Forge"
instance_repo = "vole-instance"
```

Restart Vole after changing `vole.toml`. Then create the first instance admin on
the host and issue their passkey enrollment link:

```sh
sudo -u vole vole admin --config /etc/vole/vole.toml \
  account create admin --key /tmp/admin.pub --role admin
sudo systemctl enable --now vole
vole admin --remote ssh://git@forge.example.com:2222 account invite admin
```

Open the enrollment link in a private browser window and register a passkey.
Vole uses passkeys for browser sign-in and SSH keys for Git; there is no password
database. Browser sign-in requires an HTTPS `public_url`, so keep TLS configured
even for an internal team.

The customization repository named by `instance_repo` supplies the landing-page
introduction, favicon, and shared CSS; see
[Customization](../customization.md). It is private by default and is an
ordinary repository rather than a separate service.

## 2. Create accounts and bring people in

Create a person's account with their SSH public key:

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  account create alice --key alice.pub
```

To start with browser access instead, omit `--key` and issue an enrollment link:

```sh
vole admin --remote ssh://git@forge.example.com:2222 account create alice
vole admin --remote ssh://git@forge.example.com:2222 account invite alice
```

Send the enrollment link through a private channel. After signing in, Alice can
add another passkey or an SSH key from **Account**. To add a passkey on a device
where hers is not synced, she can confirm with an existing passkey under
**Account → Security → Add credential → Device Link** and scan the QR code, or
run `vole passkey enroll --qr` with her SSH key;
both print a one-time link for the new device. An admin can also add a key for
someone:

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  account add-key alice --key alice-laptop.pub
```

Account names are permanent and appear in branches, approvals, locks, and
history; choose them carefully. Alice can sign in and push, but creating an
account grants no repository access. Grant repository roles in the next step.
If Alice loses every passkey, she can still run `vole passkey enroll` from a
clone with her SSH key to add a new passkey; otherwise issue a fresh enrollment
link with `account invite`. An SSH key preserves Git access and can authorize
that link, but it does not itself sign in to the browser.

For shared automation, create bot accounts rather than sharing a person's key:

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  account create ci-runner-1 --bot --key ci-runner-1.pub
```

A bot cannot sign in to the browser or become an instance admin. Its repository
role still decides what it can do.

## 3. Create repositories and assign roles

Create the repository and make its owner a repository admin:

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  repo create platform --description "Internal platform"
vole admin --remote ssh://git@forge.example.com:2222 \
  acl set-role platform you admin
```

New repositories are private: their default role is `none`, and only an
instance admin can read them until you grant access. The default branch is
`main`; a repository admin can change the description, default branch, or
visibility under **Settings → General**.

Grant each person the smallest role that fits their work:

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  acl set-role platform alice maintainer
vole admin --remote ssh://git@forge.example.com:2222 \
  acl set-role platform bob contributor
vole admin --remote ssh://git@forge.example.com:2222 \
  acl set-role platform carol reader
```

| Role | What it is for |
|---|---|
| `reader` | Read-only access: clone, fetch, browse repository pages, and read releases |
| `contributor` | Discuss issues, push `contrib/<account>/` branches, upload LFS objects and locks, and open change requests |
| `runner` | CI identity: lease jobs, report checks that count, publish declared artifacts and sites, and publish the `paca` image branch |
| `maintainer` | Shared branch pushes, issue triage, approvals, and repository secrets, in addition to contributor and runner access |
| `admin` | Repository settings, access rules, protected-branch pushes, lock overrides, and metadata repair |

`runner` sits between `contributor` and `maintainer`. Maintainers and admins
count as runners implicitly. A **maintainer** can push shared branches and
approve changes; a **contributor** works in their own namespace and needs a
maintainer to allow CI for each exact tip. Use `contributor` for people whose
changes must always be gated, and `maintainer` for trusted reviewers who also
need to push shared branches.

Instance-wide roles apply only to public repositories; an explicit repository
entry is what opens a private repository. An instance admin administers every
repository, including private ones. Inspect the result with:

```sh
vole admin --remote ssh://git@forge.example.com:2222 acl show platform
```

To remove an explicit entry, set the role to `none`. Setting the repository
default role to `reader` would make it public; keep `none` for a private team.

## 4. Add a verification workflow

Clone over SSH and add a workflow that tests every branch, including
contributor branches:

```sh
git clone ssh://git@forge.example.com:2222/platform.git
cd platform
```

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
    image: paca://rodent.software/paca/images/golang:1.27.4-bookworm-amd64@sha256:fa0aafc74e89bb9effb1de459f0a1c72636b255a30d3522591643f47154ef52a
    network: bridge
    env:
      GOCACHE: /cache/go-build
      GOMODCACHE: /cache/go-mod
    steps:
      - name: test
        run: go test ./...
```

Use your project's language and pinned image. Validate and try the job before
pushing when Paca is available locally:

```sh
vole workflow check
vole workflow run verify
git add .vole/workflows/verify.yaml
git commit -m "Run tests in CI"
git push -u origin main
```

Workflow and image definitions are code: they execute on a runner. Review changes
to `.vole/workflows/` and `.vole/images/` the same way you review source.

## 5. Protect branches and require review

Protect the integration branch, require an approval from another maintainer,
require trusted CI results, and optionally require a linked issue for new change
requests:

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  acl protect add platform refs/heads/main
vole admin --remote ssh://git@forge.example.com:2222 \
  acl set-approvals platform 1
vole admin --remote ssh://git@forge.example.com:2222 \
  acl checks enable platform
vole admin --remote ssh://git@forge.example.com:2222 \
  acl require-issues enable platform
vole admin --remote ssh://git@forge.example.com:2222 \
  acl protect list platform
```

Raise `set-approvals` to `2` for stronger review, and add patterns such as
`refs/heads/release/*` for shared release branches. An approval names the exact
base and head commits; a new push needs a fresh approval and new CI results, and
an author cannot approve their own request. If the base moves and a fast-forward
is impossible, Vole tests the combined merge result before landing.

Only results from the `runner` role, maintainers, or admins count as required
checks. Admins can push protected branches directly, and Vole records that
override in `data/audit.log`. Use `vole change approve`, `vole change merge`, or
the browser's review page; landing a linked request closes its issues.

A contributor's branch does not run CI until a maintainer chooses **Allow CI**
for that exact commit. Allowing a run executes the proposed workflow and image
definitions and delivers the repository secrets those jobs declare, so review
them before allowing it. Every new commit waits for another decision.
Maintainers who push shared branches trigger CI immediately.

## 6. Add a CI runner

Create a dedicated bot account for the runner and grant it the `runner` role on
the repository. For a private repository, the explicit repository entry is what
matters; a public instance-wide role does not open it:

```sh
vole admin --remote ssh://git@forge.example.com:2222 \
  account create ci-runner-1 --bot --key ci-runner-1.pub
vole admin --remote ssh://git@forge.example.com:2222 \
  acl set-role platform ci-runner-1 runner
```

Install Paca and its guest assets on a separate runner host, generate a key for
the runner service account, and pin the instance host key in a `known_hosts`
file. [Runners](../runner.md) and
[Set up a runner on Linux](../deploy/linux.md#set-up-a-runner-on-linux) cover the
host setup. Start a runner with the labels, memory, CPU count, and concurrency
the team needs:

```sh
vole runner --remote ssh://git@forge.example.com:2222 \
  --label team --network bridge --memory 4G --cpus 2 \
  --jobs 2 --known-hosts ~/.ssh/known_hosts --guest linux/amd64
```

Use `runs-on: team` in a workflow when it should land on that pool, or add
labels such as `gpu` for specialised machines. Check **Admin → Runners** for
connected slots, and inspect jobs with:

```sh
vole run list --state failed --limit 10
vole run show <run-id>
vole run logs <run-id>
```

A runner holds a trusted identity: every account that may run this repository's
jobs can read the secrets those jobs declare. Keep one long-lived key per
machine, use `acts-as` for per-run bot credentials, and retire the runner account
or remove its key when the machine is replaced. A runner can execute only jobs
for repositories where its account holds `runner`; maintainers and admins count
implicitly.

## 7. Store deployment secrets

Keep repository secrets on the instance, not in the repository or workflow
file. Write a value from a file or standard input:

```sh
vole secret set platform DEPLOY_TOKEN --from-file deploy-token.txt
vole secret list platform
```

A job names only the secrets it reads, and the value arrives as an environment
variable:

```yaml
jobs:
  deploy:
    guest: linux-amd64
    image-file: deploy
    network: bridge
    secrets: [DEPLOY_TOKEN]
    steps:
      - name: deploy
        run: |
          set -eu
          : "${DEPLOY_TOKEN:?DEPLOY_TOKEN is not set}"
          ./deploy.sh
```

A declared secret with no stored value leaves the variable unset and adds a note
to the log; the shell check makes it required instead. Vole mounts delivered
values read-only at `/run/vole/secrets.env` in the VM. Every process in that VM
can read them; Vole masks delivered values in logs on a best-effort basis, but a
transformed value or a file published as an artifact or site is not masked.
Rotate a value by setting it again; records keep the value version each run
used.

Secrets are sealed in `data/instance.db` with `data/secrets.key`. Back up the
key separately from the database, and treat every account with `runner`,
`maintainer`, or `admin` access as able to reach values its jobs declare. See
[Repository secrets](../workflows.md#repository-secrets) for the delivery and
masking rules.

## 8. Publish internal releases and assets

For internal builds, create an annotated tag with release notes, attach files or
a directory, and use a channel for a stable download URL:

```sh
vole release create v1.0.0 -F notes.md
git push --follow-tags
vole release attach v1.0.0 dist
vole release channel set stable v1.0.0 -m "Current internal release"
```

A tag workflow can build and attach files with `release: true`; the job must run
for an annotated tag. Anonymous visitors receive `404` for releases in a private
repository, and teammates read the release page after signing in. A release
targeted by a channel is frozen until the channel moves, and channel changes are
audited.

Use Git LFS for large binaries, media, or build inputs. The contributor role can
upload LFS objects and take locks for its branches, while repository admin can
override a lock with `git lfs unlock --force <path>`. Configure
`lfs_object_max_bytes` and `repo_max_lfs_bytes` before large files arrive; see
[LFS and file locking](../lfs.md) and
[Set resource limits](../configuration.md#set-resource-limits).

Sites are public-only: a private repository's site returns `404`, and there is no
browser sign-in on a site host. Keep confidential documentation in repository
Markdown or issues rather than under a `pages:` deployment. If a project has a
public-facing companion site, publish it from a public repository. See
[Sites](../sites.md).

## 9. Operate, review access, and recover

- **Back up the instance.** Stop the service for a point-in-time copy, run
  `vole admin db backup backup`, and copy `data/repos`, `data/lfs`, `data/logs`,
  `data/acme`, `data/ssh_host_ed25519_key`, and `data/audit.log`. Store
  `data/secrets.key` separately from the database backup. Test a restore before
  relying on it; [Back up and restore](../backup-and-restore.md) has the complete
  procedure.
- **Upgrade after a backup.** Upgrade the instance packages first, then runner
  hosts with the same repository; database migrations run on start. Read the
  release notes and verify sign-in, clones, CI history, releases, and runner
  connectivity afterward.
- **Review access periodically.** Use `acl show` for repository roles and
  `account credentials` for keys and passkeys. Remove a key with `account rm-key`
  and a passkey with `account rm-credential`; revoke browser sessions with
  `account revoke-sessions`. Retire an account with `account retire` when
  somebody leaves. Retirement keeps history and reserves the permanent name.
  The last active instance admin cannot be retired.
- **Watch the audit log.** Roster and role changes, forced overrides, merges
  through review, runner actions, secret reads, and privileged pushes are
  recorded in `data/audit.log` and the Admin audit page. Ship a copy to storage
  the Vole service account cannot modify.
- **Set resource bounds.** For a shared private instance, set
  `repo_max_refs`, `repo_max_metadata_entries`, `repo_max_metadata_bytes`,
  `repo_max_bytes`, `repo_max_lfs_bytes`, `max_blob_bytes`, `lfs_object_max_bytes`,
  `max_jobs_per_repo`, and `ssh_max_connections` explicitly instead of relying
  on unlimited defaults. See [Configuration](../configuration.md#settings).
- **Keep private content private.** Private repository pages, clone URLs, LFS
  downloads, releases, and sites return `404` to anonymous readers. Clones read
  over SSH; pushes are always over SSH; browser writes use passkey sessions.
  Anyone with an SSH key for an account still possesses that account's access,
  so protect keys and retire accounts promptly.

## Next

- [Accounts and access](../accounts-and-access.md) — roles, passkeys, SSH keys,
  bot accounts, sessions, and retirement.
- [Change requests](../change-requests.md) — review, approvals, combined
  results, and landing rules.
- [Workflows](../workflows.md) and [Runners](../runner.md) — CI definitions,
  secrets, artifacts, runner trust, and scheduling.
- [Backup and restore](../backup-and-restore.md) — backup, restore, and
  off-machine retention.
