---
author: keenan
created: 2026-12-09T21:00:24Z
reply_to: ""
---
Blocked on the instance, and the audit found one more repository.

The conversion is written and passes locally (`vole workflow check`, `go test
./ci/`, and a local `vole workflow run verify` that built the new Pacafile and
ran the full race suite in it), but pushing it is still refused by pre-receive:
the instance is running a build from before #470, so it parses `.vole/images`
with the old reader and reports the Pacafile as a missing definition. The branch
is held locally until the forge is upgraded to a build containing #470 (0d67504).

Audit of the repositories on the instance for `.vole/images`:

- `vole`: `verify.yaml`, `release.yaml` — converted on the held branch.
- `paca`: `verify.yaml`, `release.yaml` — still the old shape; needs the same
  conversion in the Paca repository.
- `homebrew-tap`, `vole-instance`: none.

So the order is: upgrade the instance, land this repository's conversion, land
Paca's conversion, then delete `parseLegacyImage`, `legacyShape`, and the
"Migrating from the old shape" section. Removing the reader before Paca's
conversion would make every push there fail.
