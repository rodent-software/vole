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

<figure class="doc-figure">
  <a href="../assets/screenshots/images.webp" target="_blank" rel="noopener"><img src="../assets/screenshots/images.webp" alt="The Images tab on the Paca repository listing alpine, debian, and golang images with their tags, digests, platforms, sizes, update times, and pull references."></a>
  <figcaption>The Images tab on the Paca repository lists each image's tags, platforms, digests, and copyable pull reference.</figcaption>
</figure>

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

Git LFS upload needs contributor access or higher, the same write rule a branch
push uses, while pushing the `paca` branch needs the runner role. A contributor
can therefore upload blobs for a branch it may push, but cannot name them in the
image store.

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

The base-image set is published on the `paca` branch of the Paca repository, so
it appears under that repository's Images tab. It follows the same model as any
other store: one `paca` branch, the same read and write rules, and the same
Images tab. There is no separate base-image configuration, and no OCI registry
in the path.

A base image is a prepared Paca artifact: a distribution rootfs, Paca's guest
agent, and a pinned manifest. Workflows use it directly with `image:`, or as the
`from:` of a Pacafile under `.vole/images/` that installs the packages their steps
need.

The Paca project publishes the set here; its definitions and rebuild script live
in the Paca repository too. The exact reference is part of the manifest digest,
so an instance that publishes under another name gets another digest; use the
reference and digest its pipeline printed.

| Reference | Platform | Digest |
|---|---|---|
| `paca://rodent.software/paca/images/golang:1.27.4-bookworm-amd64` | linux/amd64 | `sha256:fa0aafc74e89bb9effb1de459f0a1c72636b255a30d3522591643f47154ef52a` |
| `paca://rodent.software/paca/images/debian:bookworm-amd64` | linux/amd64 | `sha256:5e6535980b526b89e58e1bcb82207cface551d5b324904989303e8ecffdadf0c` |
| `paca://rodent.software/paca/images/alpine:3.22.8-amd64` | linux/amd64 | `sha256:c359e92c5b31e759d4cf5a6183fb4eba5ae1624eeedc07289b94ece2971d06b2` |
| `paca://rodent.software/paca/images/golang:1.27.4-bookworm-arm64` | linux/arm64 | `sha256:8e7e81aeef2e4a6c1301bac39dbef8d79b38da9f54d9bfc3fe0d31c28de3f5c6` |
| `paca://rodent.software/paca/images/debian:bookworm-arm64` | linux/arm64 | `sha256:b603320fce748ba06040b5844e81bff63b57f03611a1d696413c8d791384d670` |
| `paca://rodent.software/paca/images/alpine:3.22.8-arm64` | linux/arm64 | `sha256:f0c6d977af9ed641b272c4750fc2818665c5bff3b6f4d2e14d8a78dae2d69406` |

`rodent.software` is the instance's SSH name. The digest is the image; a tag is
only an alias, and a rebuild publishes a new digest. Workflows that need a
reproducible build pin the digest.

An architecture is part of the tag because a Linux guest runs the host
architecture. Use the tag that matches the runner, and declare the guest in the
workflow, such as `guest: linux-amd64`; the scheduler will not lease a
`linux-amd64` job to an arm64 runner, and the image's own guest is checked before
the VM starts.

macOS base images are not hosted here. A macOS guest is built from an Apple
installer or a local disk image, and its Xcode and licensing state belong to the
host that runs it. Build one with Paca and keep it on that host; a macOS job can
still pull a prepared image from the `paca` branch of any repository.

Windows base images are prepared VHDX disks imported with
`paca image import <name> --os windows --arch amd64 --disk <file>.vhdx` and
marked with `paca image prepare <name>`. The VHDX must already have
`paca-agent.exe` installed as the `paca-agent` service; `paca image prepare`
records where that service lives. They run only on a Windows amd64 host with
Hyper-V, and can be pulled from a `paca` branch like other prepared images.

### Rebuild and publish

The build pipeline is `scripts/build-base-images.sh` in the Paca repository. It
unpacks the distributions' rootfs tarballs, imports each tree and Paca's guest
agent, and publishes the result:

```sh
PACA_REMOTE=ssh://git@forge.example.com/paca.git \
  paca/scripts/build-base-images.sh amd64 arm64
```

The script prints one `paca://` reference per image with its manifest digest.
`PACA_PREFIX` overrides the prefix derived from `PACA_REMOTE`. No Docker, Podman,
or OCI registry is used; `debugfs` extracts the Debian cloud root partition
without mounting it, so an arm64 base can be assembled on an amd64 host. The Go
images are also Pacafiles under Paca's `images/` directory.

A runner pulls base images with its normal SSH identity. For the instance named
by its `--remote`, it uses that instance's `paca` repository automatically when
no Paca remote is configured. Set `PACA_REMOTE` or list another store in
`<PACA_HOME>/remotes.json` to override that or pull from another repository:

```sh
PACA_REMOTE=ssh://git@forge.example.com/paca.git
```

## Migrating from OCI references {: #migrating-from-oci-references }

A workflow `image:` and an image-file `from:` no longer accept an OCI reference.
A push that still names one fails with a message saying to use a Paca reference.
The change is deliberate: Vole does not pull, flatten, import, or merge an OCI
image for a job.

| Old reference | Replace with |
|---|---|
| `golang:1.27-bookworm`, `golang:1.27-bookworm@sha256:...` | `paca://<instance>/paca/images/golang:1.27.4-bookworm-amd64@sha256:<digest>` |
| `golang:1.27.4-bookworm@sha256:4fa7c968...` | the same pinned Go base reference |
| `alpine:3.22` | `paca://<instance>/paca/images/alpine:3.22.8-amd64@sha256:<digest>` |
| `debian:bookworm` | `paca://<instance>/paca/images/debian:bookworm-amd64@sha256:<digest>` |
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
digests the project's own builds published. A Pacafile under `.vole/images/` is
the right place for packages only one job set needs; keep the base small and
shared. The [image reference](workflows.md#image-reference) lists what Vole adds
to a definition.

A local prepared image name still works for `vole workflow run` on a machine
that already has the image. It is not a substitute for a published reference in
a workflow that a runner leases.

## Related

- [Workflows](workflows.md) — the `paca://` image a job runs in.
- [Runners](runner.md) — the Paca store environment a runner uses.
- [LFS and file locking](lfs.md) — the object store behind the pointers.
