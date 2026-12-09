---
title: "Make Pacafile the only in-repo image definition"
state: merged
author: keenan
base: main
head: 0d6750455392528ddaf0a75068bf6e20eba8cc0e
head_ref: pacafile-image-definitions
closes:
  - 01M9E6CDSRCESF0ZGE7B3BYCJW
created: 2026-12-09T20:36:32Z
merged_base: c1ed2aec845421272613f9b6450cfa2dcf1f5ddc
merged_head: 0d6750455392528ddaf0a75068bf6e20eba8cc0e
merged_by: keenan
merged_at: 2026-12-09T20:53:33Z
---
Closes #469. A `.vole/images` file is now a Pacafile, parsed by Paca's own
`pacafile` package, and Vole keeps only naming, pinning, and the policy a runner
can honour. This was designed in the issue thread; the interesting part is how it
lands.

**Why it is staged.** The pre-receive check runs on the instance, so a branch
that both taught Pacafiles and converted this repository's definitions cannot be
pushed: the server sitting there knows only the old shape (the first attempt was
rejected exactly there). So this change teaches both and converts nothing:

- `ci/image.go` parses a Pacafile and applies Vole's policy: name matches the
  file, `spec.platform` matches the job, `from` is a digest-pinned `paca://`
  reference, `output.ref` is local, only `run` steps, and the fields the runner
  does not honour are refused with a reason.
- `parseLegacyImage` reads the old `version`/`from`/`env`/`run` shape with its old
  rules and produces the same `ImageDef`, so the executor and the cache key do not
  fork. It is marked for deletion once every instance has this release.
- The runner still builds with create/exec/commit, so **no Paca upgrade is
  needed** to run this. It now accepts Paca's step list, including per-step
  `env`/`cwd`/`user`/`shell` and the `build.env` vs `image.env` split.
- The imported Paca surface is `pacafile` and `artifact` only: pure Go, no cgo,
  about 42 KiB on the binary, fetched through the forge's go-import endpoint.

**Follow-ups, after this is deployed:**

1. Convert this repository's `.vole/images/verify.yaml` and `release.yaml` to
   Pacafiles (the verify workflow already builds the same image from a Pacafile
   definition in tests, so the conversion is mechanical).
2. After a deprecation window, delete `parseLegacyImage`/`legacyShape`, so there
   is exactly one reader.

**Verification.** `vole workflow check`, `gofmt -l .`, `go vet ./...`, the full
`go test ./...`, and `vole workflow run verify` in a Paca VM, including the race
suite, docs build, CLI-reference diff, and license gate. The verify run built a
new Pacafile image and ran the suite in it.
