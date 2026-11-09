---
title: "Serve repositories from the root of the URL space"
state: merged
author: keenan
base: main
head: b7396a1155147a13c5595216f204a545e9f74202
head_ref: root-level-repo-urls
created: 2026-11-09T17:21:50Z
merged_base: d37d301fd4881ee37855387377db5a7aed843017
merged_head: b7396a1155147a13c5595216f204a545e9f74202
merged_by: keenan
merged_at: 2026-11-09T17:26:48Z
---
A repository now owns the root of the URL space. `/<name>` is its page,
`/<name>/issues/12` its tabs, and `/<name>.git` its Git transport, so the URL a
person opens, the URL a clone copies, and the Go module path are the same name
with no owner segment and no `/r/` prefix in the way. The forge's own pages moved
under `/-/`.

**This is stacked on #253** (module path + go-import). The last two commits are
this change; landing #253 first makes this a clean two-commit diff. The go-import
probe is moved to the new pre-router here, because with a repository at `/<name>`
it can no longer be served by the catch-all.

## The two spaces

- Repositories: `/<name>`, `/<name>.git`. Repository names are `[a-z0-9][a-z0-9._-]*`
  and cannot start with `-`, so `/-/` can never be a repository and the router
  needs no reserved-name list to keep the spaces apart.
- Forge: `/-/admin`, `/-/u/<account>`, `/-/users/...`, `/-/activity`, `/-/login`,
  `/-/register`, `/-/invite`, `/-/account`, `/-/search/palette`, `/-/status`,
  `/-/runners`, `/-/healthz`, `/-/repos/new`, `/-/auth/...`, `/-/logout`,
  `/-/dev/login`.
- Kept at the root because a URL cannot move them: `/`, `/robots.txt`,
  `/sitemap.xml`, `/sitemap-pages.xml`, and assets at `/-/static/`.

Consequences worth reviewing:

- **Assets moved to `/-/static/`.** A subtree pattern like `GET /static/` cannot
  coexist with one-segment-wildcard repository routes: for `/static/counts`, Go's
  mux sees `GET /{name}/counts` and `GET /static/` as overlapping with neither
  more specific and panics at registration. `/-/static/` makes the conflict
  impossible instead of special-casing one route.
- **The transport is recognised before the router.** A wildcard fills a whole
  path segment, so `/<name>.git` cannot be a route. `server/forgepaths.go` hands
  such requests to the Git proxy; `githttp.Route` now parses `/<name>.git/<rest>`
  directly (no internal `/git/` prefix), and LFS stays on the mux at
  `/<name>.git/info/lfs/...`. Unclean paths are left to the mux so its redirect
  still applies to them.
- **No aliases.** `/r/...`, `/git/...`, `/static/...`, `/u/...`, `/admin`,
  `/login` are 404. A test pins that so the old shapes cannot creep back.
- **Reserved names shrink to four.** `repo.ValidateName` refuses `static`,
  `robots.txt`, `sitemap.xml`, `sitemap-pages.xml`. A repository called `admin`,
  `u`, `r`, or `activity` is now ordinary and tested to render at its own path.
- **Robots and sitemaps** describe the new surface; per-repository entries are
  `/<name>/sitemap.xml` and `<loc>` values are the new pages.

## Scope of the diff

Route table (`server/routes.go`), URL construction across handlers, templates,
activity events, sitemaps, robots, the instance repository's starter README,
CLI-printed links (`client.Actor.Page`), the theme/asset URLs, and the static
asset paths in CSS. Tests and docs follow. 169 files before the docs commit; the
second commit is documentation only.

## Verification

- `./vole workflow check` and `./vole workflow run verify` pass (format, vet,
  build, licenses, govulncheck, packages, deployment files, markdown links, race
  tests).
- New `TestRepositoryOwnsTheRootOfTheURLSpace` covers `/<name>`, the clone
  advertisement at `/<name>.git/info/refs`, bare `/<name>.git`, `/-/healthz`,
  `/-/static/`, and that the old paths are 404.
- `TestRepositoryNameNeedNotAvoidTheForge` creates a repository named `admin` and
  checks its page is the repository while `/-/u/<account>` remains the forge's.
- `TestGitTransportIsAbsentWhenGitHTTPIsOff` covers the disabled transport.
- `TestValidateNameReservesOnlyTheForgeRoot` covers the four reserved names and
  that `admin`, `u`, `r`, `activity`, `login`, `users`, `git` are allowed.
- Existing clone, push-over-HTTP, LFS, go-import, robots, sitemap and page tests
  were updated and pass.
