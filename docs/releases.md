# Releases

A Vole release is an annotated Git tag. Its message contains the release notes,
its tree contains the source, and attached files provide binaries or other
downloads. Tags, notes, and attachment pointers travel with repository history.

## Create a release

Write Markdown notes, create the tag, and push it:

```sh
vole release create v1.0.0 -F notes.md
git push --follow-tags
```

Plain Git creates the same release:

```sh
git tag -a v1.0.0 -F notes.md
git push --follow-tags
```

Use an annotated tag. A lightweight tag appears in the release list but has no
tag message or tagger and cannot carry attached files. `release create` refuses
to overwrite an existing tag.

A maintainer can instead use **Releases → New release** in the browser. Choose a
target from the repository's branches and tags, name the tag, and write the
notes; Vole creates an annotated tag with the signed-in account as tagger.
**Edit notes** changes an annotated tag's message only before files are attached.

## Attach files

Push the tag first, then attach build outputs. A file is attached under its base
name; a directory is attached as a tree relative to the directory you name:

```sh
vole release attach v1.0.0 dist/vole-linux-amd64 dist/vole-linux-arm64
```

To publish a package layout, attach the directory that should become the
release root:

```sh
vole release attach v1.0.0 dist
# publishes apt/Packages, apt/Packages.gz, yum/repodata/repomd.xml, ...

vole release attach v1.0.0 dist/apt
# publishes Packages, Packages.gz, and the .deb files at the root
```

A path is slash-separated. Empty segments, `.`, `..`, backslashes, and control
characters are refused, and a path cannot be both a file and a directory.

Vole uploads the bytes into shared storage and writes pointers to the `vole`
branch. It refuses a pointer without an uploaded object, so a published download
cannot point at a missing file. Attaching identical content again reuses the
stored object.

Download and verify a file, including one in a nested path:

```sh
curl -O https://forge.example.com/demo/releases/v1.0.0/artifacts/vole-linux-amd64
curl -O https://forge.example.com/demo/releases/v1.0.0/artifacts/apt/Packages
sha256sum vole-linux-amd64
```

Downloads support conditional requests, `Content-Disposition: attachment`, and
byte ranges for resuming large files. Anonymous visitors receive `404` for files
in private repositories.

## Channels

A channel is a mutable alias for one annotated release. The release stays
immutable; moving the channel changes only which release its URL follows.

```sh
vole release channel set stable v1.0.0 -m "Recommended for production"
vole release channel list
vole release channel clear stable
```

A maintainer signed in to the browser can create or move a channel from
**Releases → New channel** or the **edit** link on a channel row, and clear one
from that card. The form chooses from the repository's annotated releases rather
than accepting a tag as free text. It applies the same rules as the CLI: the name
is lowercase letters, digits, and dashes, the target must be annotated, and the
move is recorded in the audit log.

`/<repo>/channels/stable` redirects to the target release page.
`/<repo>/channels/stable/<path>` serves a file attached to that release:

```sh
curl -O https://forge.example.com/demo/channels/stable/apt/Packages
```

The forge does not know about apt, yum, or any other client. A package layout is
just a directory in the release tree; the release workflow decides the paths and
the client points at the channel. A channel is server-side state in
`data/instance.db`, not a Git commit: it is consumed from the instance URL, it
needs maintain access to move, and the move is recorded in the audit log. Back it
up with the other authoritative databases. A channel whose target tag is missing
or no longer matches the recorded tag object is shown as dangling and resolves to
`404`.

## Download source archives

Each release page provides tar and gzip source downloads:

```sh
curl -O https://forge.example.com/demo/releases/v1.0.0/archive.tar
curl -OJ https://forge.example.com/demo/releases/v1.0.0/archive.tar.gz
```

Vole generates archives from the tagged tree on request and uses the tag id as
the `ETag`. Git LFS entries remain pointer files in source archives; the release
page warns when a repository uses LFS.

## Build a release in CI

A tag workflow can build and attach files with `release: true`. A glob publishes
relative to its static root; a directory publishes its tree relative to the
directory:

```yaml
artifacts:
  - path: dist/*
    release: true
  # or, for a package layout:
  # - path: dist/apt
  #   release: true   # Packages, Packages.gz, the .deb files, ...
  # - path: dist
  #   release: true   # apt/Packages, yum/repodata/repomd.xml, ...
```

The workflow writes the same attachment pointers as `vole release attach`. See
[Build a release](workflows.md#build-a-release) for a complete trigger and job.

## Immutability

After a file is attached, Vole refuses to move or delete the tag, remove a path,
or reuse a path for different bytes. You can add another path without changing
existing downloads. An admin repair is recorded in `data/audit.log`.

Release pointers participate in storage reachability, so `vole admin gc` retains
their objects. Treat a release as permanent before publishing it.

## Next

- [Install](install.md) — download and verify Vole's own release artifacts.
- [Packages and upgrades](packaging.md) — manage Vole's installed packages.
- [Workflows](workflows.md#build-a-release) — automate releases from annotated
  tags.
