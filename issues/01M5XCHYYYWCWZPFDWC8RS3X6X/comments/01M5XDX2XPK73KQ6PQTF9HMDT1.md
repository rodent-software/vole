---
author: keenan
created: 2026-10-27T00:59:27Z
reply_to: ""
---
Change request opened: #01M5XDWQFA7YJV9QX92SFDBF0K
("Build and scan with the Go 1.27.3 toolchain", head `536f08b`, merges clean
against `main`).

Scope items:

- [x] Build and release with Go 1.27.3 — `go.mod` now pins
      `toolchain go1.27.3`; both `.vole/images/*.yaml` run on
      `golang:1.27.3-bookworm`, pinned by digest.
- [x] Pin the toolchain in `go.mod`.
- [x] `govulncheck ./...` in CI and a release gate — new step in
      `.vole/workflows/verify.yaml`, and `release.yaml` gates the tag on the same
      scan before it builds anything. Scanner pinned at `v1.9.0`, the way nfpm
      already is.
- [x] Update dependencies — `x/net` 0.61.0, `libc` 1.79.1, `msgp` 1.6.5,
      `regexp2/v2` 2.11.0, `cbor/v2` 2.9.6, `fwd` 1.2.1, `x/sys` and `x/text`
      already current.
- [x] Reproducible release build — `-trimpath` and `CGO_ENABLED=0` were already
      there; added `SOURCE_DATE_EPOCH` from the tag's commit time (nfpm honours
      it) and `-buildid=` in the link flags.
- [ ] `golangci-lint` — no config or invocation exists in the repository; `go vet`
      on the pinned toolchain is the static check a push must pass, and it is now
      1.27.3 by construction. The binary on this machine is a developer-local
      2.12.2 built with go1.26.8 and is not part of the build. Adding a linter to
      CI changes what every branch must pass, so I left it out of this change.

Results, from `vole workflow run verify` in the pinned image: `gofmt`, `go vet`,
`go build`, `go test -race -count=1 ./...`, packaging, and links all pass, and
`govulncheck` reports **0 reachable vulnerabilities** (it was 13 on 1.27.1).

Still open on the scan: `GO-2026-5932`, the unmaintained
`golang.org/x/crypto/openpgp` package. It is a module finding only — Vole does not
import it and `x/crypto` is already at its latest v0.58.0 — so there is nothing to
upgrade away from.

No runner is registered with this instance (`vole serve` is the only process), so
the branch's CI is queued, not run. The change request needs review and an
approval from another account before it can land.
