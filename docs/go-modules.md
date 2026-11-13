# Go modules

Vole serves Go module discovery metadata for every public repository. A module's
import path is the instance host followed by the repository name, with no separate
vanity-import service:

```text
<host>/<repository>
```

For example, Vole's own module is `rodent.software/vole`.

## Configure a module

Set the instance's canonical origin:

```toml
public_url = "https://forge.example.com"
```

Make the repository public and use the matching module path in its `go.mod`:

```go
module forge.example.com/demo
```

From another Go project, fetch it normally:

```sh
go get forge.example.com/demo
```

The host cannot include a port in a Go module path. An instance available only at
`https://forge.example.com:8443` can serve Git and web pages, but its repositories
cannot use that host and port as import paths; clone them by URL instead.

## How discovery works

The `go` command requests the import path with `?go-get=1` and reads the returned
`go-import` metadata:

```sh
curl -s 'https://rodent.software/vole?go-get=1'
```

The HTML includes:

```html
<meta name="go-import" content="rodent.software/vole git https://rodent.software/vole.git">
```

Go then clones `https://rodent.software/vole.git` and resolves packages and
versions from its Git refs. A package below the repository root uses the same
metadata: `rodent.software/vole/server/web` resolves within the
`rodent.software/vole` module.

The repository page is `/<repository>`, and its Git transport is
`/<repository>.git`. Both names therefore agree with the import path.

## Public and private repositories

Go discovery is anonymous. Vole answers metadata requests only when an anonymous
reader can clone the repository, and returns `404` for private repositories so
the probe does not disclose their existence.

For a private module, clone it where the build runs and use a `replace` directive
to point at that checkout, or mirror a public repository for downstream users.
Renaming a published repository changes its import path and breaks downstream
modules; keep the original name or update those modules.

Repository names are unique on an instance. The reserved root names are `static`,
`robots.txt`, `sitemap.xml`, and `sitemap-pages.xml`; names beginning with `-` are
also unavailable because forge pages live under `/-/`.

## Next

- [Configuration](configuration.md#public-url) — set the origin used in import
  metadata.
- [Releases](releases.md) — publish the tags Go resolves as module versions.
- [Sites](sites.md) — host project documentation beside the module.
