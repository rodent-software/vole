---
title: "Build workflow images with Paca directly, not OCI imports"
state: closed
author: keenan
created: 2026-12-08T02:27:35Z
labels:
  - ci
---
The direction is Paca-native images only. Vole should not pull, flatten, or import OCI images for workflow jobs.

CR #452 (`feat/paca-only`) currently adds an interim OCI bridge: `ci/execute/paca/oci.go` pulls an OCI reference with `go-containerregistry`, flattens it to a rootfs, imports it with `paca image import`, and merges the OCI process config. This issue tracks removing that bridge and making the workflow image model Paca-native.

## Decision

- A workflow's `image:` is a Paca image reference, for example `paca://forge.example.com/paca/base-images/alpine:3.22@sha256:...`.
- An `image-file:`'s `from:` is a Paca image reference too, not an OCI reference.
- Vole does not use `go-containerregistry`, Docker credentials, or an OCI registry for workflow images.
- Images are built by Paca from Paca base images. Vole hosts the base-image set in its own Git + LFS store and publishes them by digest.

## Base images to host

A small, versioned set, built and published from Vole:

- `macos-tahoe` (arm64, prepared macOS guest)
- `alpine` (3.22, amd64 and arm64)
- `debian` / `bookworm` (amd64 and arm64)
- `golang` at the toolchain version Vole's verify and release workflows use
- whatever else the project actually needs; do not mirror every upstream image

Each image is a prepared Paca artifact (rootfs or disk/NVRAM plus `agent.json`), pinned by digest, with a rebuild schedule and notes.

## Work

- [ ] Decide whether #452 lands as an interim bridge or is reworked before landing. If it lands, treat the OCI path as temporary and remove it; do not make OCI import part of the final model.
- [ ] Publish the base-image repository and its build pipeline in Vole, Paca-native.
- [ ] Change image resolution so `image:` and `image-file.from:` accept Paca references (and local prepared names), and reject OCI references with a migration message.
- [ ] Remove `go-containerregistry`, OCI flattening and extraction, Docker keychain handling, and OCI-specific process merging from Vole.
- [ ] Build image-file recipes with Paca directly. Decide whether `.vole/images` remains the recipe format or becomes a Pacafile; either way the build runs in Paca, not an OCI builder or Dockerfile.
- [ ] Keep Linux image-file builds native: boot the Paca base, run the recipe steps, export or commit the result without OCI layers.
- [ ] Update workflow docs, runner docs, the image reference, and a migration table (`alpine:3.22` → the hosted Paca reference).
- [ ] Add an integration test that runs a workflow with no OCI registry access and no Docker or Podman installed.

## Open questions

- Repository layout: one base-images repository per instance, or a Vole-hosted repository with tags and releases?
- Do image references use `paca://` only, or also a short local/prepared name?
- How are private or proprietary base images handled? A separate Paca remote?
- What is the Windows story (HCS/Pacafile), and does it reuse the same base-image repository?
- Does `.vole/images` survive, or is Pacafile the only build format?
- How do repositories migrate existing OCI `image:` and `from:` references without silently changing what ran?

## Acceptance

- A workflow runs on a fresh Paca runner with no OCI registry access and no Docker or Podman installed.
- `image:` and `image-file.from:` resolve to Paca images published from Vole.
- `go-containerregistry` is gone from Vole.
- The docs list the supported base images and their digests.
