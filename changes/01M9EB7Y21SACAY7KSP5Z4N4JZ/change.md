---
title: "Delete the image definition reader Vole used before Pacafiles"
state: merged
author: keenan
base: main
head: b632be493aa46f0fa4f50ac3e26ae2b4c38fc1b5
head_ref: remove-image-legacy-reader
closes:
  - 01M9E8BMYQW7X18YCBZ708PPJ6
created: 2026-12-09T21:27:08Z
merged_base: 4441281c18e6b94dcfe83ff13c900b4f6fd74f56
merged_head: b632be493aa46f0fa4f50ac3e26ae2b4c38fc1b5
merged_by: keenan
merged_at: 2026-12-09T21:45:07Z
---
Closes #471. The old `version`/`from`/`env`/`run` reader was an upgrade shim: the pre-receive check runs on the server, so a repository could not push a conversion to an instance that had not learned Pacafiles. Both repositories with definitions are now converted (#472 here, and Paca's #103), both pass CI, and the instance and its runner run the release that reads Pacafiles. The shim can go.

Removed: `legacyImageDef`, `parseLegacyImage`, `legacyShape`, and the branch in `ParseImage` that reached them. What stays is a small check that refuses a document with none of a Pacafile's top-level keys by name — "a .vole/images file is a Pacafile: add apiVersion, kind, metadata and spec" — so a repository following an old example gets the migration sentence instead of a YAML field error. That is a message, not a second schema.

The workflow check also loses its "a legacy definition has no platform" exception, so every definition's platform must now match its job's.

**Stacks on #472.** The branch contains that conversion commit; land #472 first and this diff becomes the removal alone.

**Deploy after both conversions are merged.** Deploying this while a repository still holds old-shape definitions would make its next push fail pre-receive. That means #472 and Paca's #103 first, then this.

Verified with `gofmt -l .`, `go vet ./...`, the full `go test ./...`, and a local `vole workflow run verify --memory 4G`, which passed in the built image.
