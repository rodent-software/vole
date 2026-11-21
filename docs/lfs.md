# LFS and file locking

Git LFS keeps large file contents outside Git history while leaving small
pointer files in each commit. Vole stores the contents on your instance and
shares identical objects across repositories. File locks prevent concurrent
edits to binary files that Git cannot merge.

## Track large files

Install Git LFS once per machine, then track file patterns from a repository
clone:

```sh
git lfs install
git lfs track "*.psd"
git add .gitattributes art/hero.psd
git commit -m "Add the hero art"
git push origin main
```

Clone through the repository's normal URL. Use HTTPS for an anonymous,
read-only checkout, or SSH if you will take file locks (see below):

```sh
git clone https://forge.example.com/demo.git
git clone ssh://git@forge.example.com/demo.git
```

LFS reads over an HTTPS clone use the same service as anonymous Git reads.
Writes authenticate with the SSH key used for Git pushes; no separate token or
storage server is required. An SSH clone carries both reads and writes over
the same key.

A repository can download only objects referenced by its own history. Knowing an
object hash does not grant access to another repository's file.

## Limits and warnings

The instance configuration controls object size and raw-binary warnings:

```toml
lfs_object_max_bytes = 2147483648
lfs_warn_bytes = 5242880
```

- Objects above `lfs_object_max_bytes` are refused.
- A raw binary above `lfs_warn_bytes` is accepted with a warning suggesting
  `git lfs track`.
- A commit containing an LFS pointer whose object was not uploaded is refused so
  the commit remains checkoutable.
- `lfs_warn_bytes = 0` disables the raw-binary warning.
- A release source archive contains the stored contents, not pointer files.

See [Set resource limits](configuration.md#set-resource-limits) for per-repository
storage quotas.

## Lock binary files

Lock a path before editing artwork, audio, models, levels, or other files that
cannot be merged:

```sh
git lfs lock art/hero.psd
git lfs locks
git lfs unlock art/hero.psd
```

The locking commands need an SSH remote. git-lfs asks the remote for the locking
API, and Vole offers it only over SSH, so a clone whose `origin` is HTTPS can
read and fetch but cannot take or list locks. Clone with the SSH URL above, or
point `origin` at it, when you will lock files.

While a lock exists, Vole rejects any push that changes that path. The server
enforces the rule even when a client has no hook installed. Current locks also
appear on `/<repo>/locks`.

An admin can override a lock, for example after its owner leaves. Vole records
the override in `data/audit.log`. Locks are temporary server state in
`data/instance.db`; they do not travel with clones and are covered by a database
backup.

## Clean up unused objects

Preview and run storage garbage collection from the instance host:

```sh
vole admin gc --dry-run
vole admin gc
```

Vole retains objects reachable from repositories, archived CI logs, and published
build artifacts. The default one-hour grace period protects recent uploads not
yet referenced by a push. See [Clean up stored files](operations.md#clean-up-stored-files).

## Next

- [Operations](operations.md#back-up-an-instance) — back up shared objects and
  lock state.
- [Releases](releases.md) — attach large versioned downloads.
- [Workflows](workflows.md#artifacts) — store CI outputs in the same object
  store.
