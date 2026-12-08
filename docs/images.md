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

## Base images {: #base-images }

Vole hosts its Linux base-image set in a repository named `base-images` on the
instance. It follows the same model as any other store: one `paca` branch, the
same read and write rules, and the same Images tab. There is no separate
base-image configuration, and no OCI registry in the path.

A base image is a prepared Paca artifact: a distribution rootfs, Paca's guest
agent, and a pinned manifest. Workflows use it directly with `image:`, or as the
`from:` of an `image-file:` recipe that installs the packages their steps need.

The Vole project's instance publishes this set. The exact reference is part of
the manifest digest, so an instance that publishes under another name gets
another digest; use the reference and digest its pipeline printed.

| Reference | Platform | Digest |
|---|---|---|
| `paca://rodent.software/base-images/images/golang:1.27.4-bookworm-amd64` | linux/amd64 | `sha256:88759c3f801f3937b5b8ca5acf05394daf2cc0acbc9479a76fc988848653fc3e` |
| `paca://rodent.software/base-images/images/debian:bookworm-amd64` | linux/amd64 | `sha256:c97ccc35ff300385e0c044c8913b7b51a098fe6a4cd1e90d462ed37da65051e4` |
| `paca://rodent.software/base-images/images/alpine:3.22.8-amd64` | linux/amd64 | `sha256:3380d749b2620e0fd7204ce4376ef6e523cec3ef873d97a1fa28294b6f8593e0` |
| `paca://rodent.software/base-images/images/golang:1.27.4-bookworm-arm64` | linux/arm64 | `sha256:09ce1e7eaca30a46d2e7890f27c7dc2745be95238b793034bb839724258ef662` |
| `paca://rodent.software/base-images/images/debian:bookworm-arm64` | linux/arm64 | `sha256:f8b4edffa65cec47de15b5418a1a614a55da8caacc49a1092c18614995f8ac7c` |
| `paca://rodent.software/base-images/images/alpine:3.22.8-arm64` | linux/arm64 | `sha256:81f217a3bcfd2e835139ee074a7fee976df2bb2c1cd4da617bdb3db4ee8d39eb` |

`rodent.software` is the instance's SSH name. The digest is the image; a tag is
only an alias, and a rebuild publishes a new digest. Workflows that need a
reproducible build pin the digest.

An architecture is part of the tag because a Linux guest runs the host
architecture. Use the tag that matches the runner. Platform and architecture
selection for `runs-on` is separate work; until it lands, a workflow that must
run on both architectures names the reference for the runner it targets.

macOS base images are not hosted here. A macOS guest is built from an Apple
installer or a local disk image, and its Xcode and licensing state belong to the
host that runs it. Build one with Paca and keep it on that host; a macOS job can
still pull a prepared image from the `paca` branch of any repository.

### Rebuild and publish

The build pipeline is `scripts/build-base-images.sh` in the Vole repository. It
unpacks the distributions' rootfs tarballs, imports each tree and Paca's guest
agent, and publishes the result:

```sh
vole admin repo create base-images --visibility public
PACA_REMOTE=ssh://git@forge.example.com/base-images.git \
  scripts/build-base-images.sh amd64 arm64
```

The script prints one `paca://` reference per image with its manifest digest.
`PACA_PREFIX` overrides the prefix derived from `PACA_REMOTE`. No Docker, Podman,
or OCI registry is used; `debugfs` extracts the Debian cloud root partition
without mounting it, so an arm64 base can be assembled on an amd64 host.

A runner pulls base images with its normal SSH identity. Set `PACA_REMOTE` to
the same repository, or list it in `~/.paca/remotes.json`:

```sh
PACA_REMOTE=ssh://git@forge.example.com/base-images.git
```

## Migrating from OCI references {: #migrating-from-oci-references }

A workflow `image:` and an image-file `from:` no longer accept an OCI reference.
A push that still names one fails with a message saying to use a Paca reference.
The change is deliberate: Vole does not pull, flatten, import, or merge an OCI
image for a job.

| Old reference | Replace with |
|---|---|
| `golang:1.27-bookworm`, `golang:1.27-bookworm@sha256:...` | `paca://<instance>/base-images/images/golang:1.27.4-bookworm-amd64@sha256:<digest>` |
| `golang:1.27.4-bookworm@sha256:4fa7c968...` | the same pinned Go base reference |
| `alpine:3.22` | `paca://<instance>/base-images/images/alpine:3.22.8-amd64@sha256:<digest>` |
| `debian:bookworm` | `paca://<instance>/base-images/images/debian:bookworm-amd64@sha256:<digest>` |
| any other OCI image | Build a Paca image for it and publish it to a `paca` branch |

For a toolchain the hosted set does not cover, build a base with Paca and push
it to a repository's `paca` branch:

```sh
paca image import my-toolchain --rootfs ./rootfs --os linux --arch amd64
paca image prepare my-toolchain
paca image push my-toolchain \
  --to paca://forge.example.com/acme/images/my-toolchain:1 \
  --remote ssh://git@forge.example.com/acme.git
```

Then pin the digest it prints in the workflow; the base-image table above has the
digests the project's own builds published. An image-file recipe is the right
place for packages that only one job set needs; keep the base small and shared.

A local prepared image name still works for `vole workflow run` on a machine
that already has the image. It is not a substitute for a published reference in
a workflow that a runner leases.

## Related

- [Workflows](workflows.md) — the `paca://` image a job runs in.
- [Runners](runner.md) — the Paca store environment a runner uses.
- [LFS and file locking](lfs.md) — the object store behind the pointers.
