---
title: "Run workflows on Paca images only"
state: merged
author: keenan
base: main
head: febc86d03f8836581608bad8c75c0530f15d843b
head_ref: paca-native-images
closes:
  - 01M99QMN129G5JR6633JAPWQRC
created: 2026-12-08T17:56:48Z
merged_base: 8978a5bf1f04578a80c87bd1ebb6f5f290d89260
merged_head: febc86d03f8836581608bad8c75c0530f15d843b
merged_by: keenan
merged_at: 2026-12-08T18:45:29Z
---
Remove the interim OCI bridge from the Paca executor. A workflow's `image:` is now a `paca://` reference or a local prepared image name, and an `image-file`'s `from:` is the same. An OCI reference is refused at validation with a migration message, and `Executor.Prepare` refuses one again before it touches Paca.

`ci/execute/paca/oci.go` is gone, along with the registry pull, rootfs flatten, import, Docker keychain and OCI process merge. `go-containerregistry`, its Docker credential dependencies, and the CC-BY-SA licence entry they needed are removed from the module graph. The rootfs import helpers that an image-file build still needs are in `rootfs.go`; nothing there knows about OCI.

`.vole/images` stays the recipe format. A Paca runner boots the `from:` Paca image in a disk-backed guest, runs the steps, exports the merged rootfs and imports it under the definition digest. The repo's verify and release definitions now use the hosted Go base.

The new `scripts/build-base-images.sh` assembles the Linux base set (alpine 3.22.8, debian bookworm, and the Go 1.27.4 toolchain image) from the distributions' own rootfs tarballs, installs Paca's guest agent, and publishes each to the instance's `base-images` repository. It builds both amd64 and arm64 on either host because the assembly does not boot the target. The published set is on the `base-images` repository's `paca` branch, listed under Images, and pinned by digest in `.vole/images`. Runners reach it with `PACA_REMOTE`; the cloud-init template and packaged `runner.env` now set it.

Docs are updated: the image reference, runner setup and remote configuration, the image build and caching model, and a migration table from the old OCI spellings. macOS base images are deliberately not hosted: an Apple guest carries the Xcode and licensing state of the host that runs it.

Verification:
- `go test ./...` passes.
- `gofmt`, `go vet`, `check-links.py`, `check-deploy.py` and `mkdocs build --strict` pass.
- `vole workflow run verify` built the verify image from the hosted base in a Paca VM and passed through the docs, licence, vulnerability, install and deployment checks. The server package was killed by this host's memory limit during the test step; the same package passes with `go test ./...` outside the VM.
- A workflow with an OCI `image:` is refused before Paca runs: `TestWorkflowRunRefusesAnOCIImage`.
