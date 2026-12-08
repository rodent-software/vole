# Images

A repository can publish Paca images on its own `paca` branch. The branch is a
machine's store, not source history: Vole reads it as a list of images, and a
push to it never runs a workflow, deploys a site, or opens a change request.

Paca is the only writer of the layout. Vole shows what the branch says and
checks the parts it can check; it does not serve image bytes. A client pulls an
image with Paca over SSH and Git LFS.

## What the branch holds

Every repository may have one branch named exactly `paca`, at
`refs/heads/paca`. There is no setting for the name: a `paca://` reference names
a repository, so a different branch name per repository would need a lookup
beside every reference.

Paca creates the branch lazily on the first image push. Before that there is no
store, and the Images tab shows an empty state rather than an error. Vole does
not create or write the branch itself.

The layout is Paca's:

```text
index.json                       names each image and its tags
manifests/sha256/<hex>.json      one manifest per digest
objects/sha256/<hex>             one Git LFS pointer per content blob
```

The content blobs are ordinary Git LFS objects in the repository's LFS store, so
the instance's LFS quota and backup rules apply to them unchanged.

## The Images tab

`/<repository>/images` lists every image on the branch with its tags, digest,
platform, size, and the time its manifest last changed. Each tag shows the exact
`paca://` reference and a copyable `paca image pull` command.

A tag is a mutable name; a digest is the image. A digest that does not hash to
the manifest it names is listed as **unverified** with the reason, and the rest
of the store still renders. A malformed `index.json` affects only the Images tab,
never the repository's other pages.

The reference is built from the instance's SSH name — `public_url` when it is
configured, otherwise the SSH listener's address — plus the repository and image
name:

```text
paca://forge.example.com/acme/images/macos:latest
```

That is the prefix Paca derives from `ssh://git@forge.example.com/acme.git`, so
the reference a page shows is the reference a client can use without extra
configuration:

```sh
paca image pull paca://forge.example.com/acme/images/macos:latest
```

## Who may read and write it

The Images tab and a clone follow the repository's ordinary read rule: a public
repository is readable by anyone, a private one by the accounts the ACL admits.
Git LFS downloads use the same rule, so a runner that cannot read the repository
cannot fetch an image either.

Pushing the branch is narrower than reading it:

- the **runner role** may publish to it with its own SSH key. That is the
  identity that already uploads the blobs and runs the repository's code, so it
  is also the one that may move the branch naming them. No `acts-as`, no change
  request, and no special credential is needed;
- a **maintainer or admin** may push it, like any shared branch;
- a **contributor** and a **reader** may not;
- a **job credential** (`acts-as`) is a run of the same account, so it inherits
  the runner rule, but it is not required for image publication.

Git LFS upload already needs the runner role, so a contributor or reader cannot
upload blobs for the store either. Upload and push are decided by the same role:
whoever can put the bytes in the store is also who can name them in an image.

The runner role does not gain any other source-branch write from this: it still
cannot push `main`, a tag, or another account's contributor branch.

## Force-push, deletion, and history

A normal push is a fast-forward. A rewrite or a deletion of `paca` is an admin
act and is recorded in the audit log (`push.force`, `push.delete`). Deleting the
branch orphans every digest a workflow or a `Pacafile.lock` still names, which is
why it is not a maintainer's routine cleanup.

Nothing else in Vole treats `paca` as a source branch:

- a push to it queues no workflow and deploys no site;
- it is not offered as a default branch, a change request's base or head, a
  compare target, a release target, or a manual-dispatch ref;
- a broad protected-ref pattern does not make it a review target: it is a store,
  not something a change request lands on;
- a pinned commit that is an ancestor of `paca` does not count as trusted code
  for CI.

A clone still fetches the branch, because it is an ordinary ref. Use Paca to
inspect or pull an image; browsing the branch as source is not the supported
view.

## Quotas and retention

The LFS quota bounds what a store may hold, and a push whose pointers name
missing objects is refused like any other LFS pointer push. Vole does not prune
images on a timer: a tag is removed by pushing an updated `index.json`, and an
object no pointer in the branch references is left for the instance's
garbage-collection sweep (`vole admin gc`, which keeps anything a live ref
reaches). A repository that grows past its quota fails at upload, not after the
store is already full.

## Shared base images

A repository that holds base images (`macos-tahoe`, `alpine`, `debian`) follows
the same model as any other: one `paca` branch, the same read and write rules,
and the same Images tab. There is no separate base-image configuration.

## Related

- [Workflows](workflows.md) — the `paca://` image a job runs in.
- [Runners](runner.md) — the Paca store environment a runner uses.
- [LFS and file locking](lfs.md) — the object store behind the pointers.
