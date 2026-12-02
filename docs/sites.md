# Sites

Vole serves static files from a repository branch at
`<repo>.<pages_domain>`. Publish a build directory as a snapshot or push the
branch directly; Vole does not run a build when a visitor requests the site.

## Enable sites

An instance admin sets the site domain and branch in `vole.toml`:

```toml
pages_domain = "pages.example.com"
pages_ref = "pages"
pages_procs = 4
pages_cache_bytes = 33554432
```

`pages_domain` is empty by default, which disables sites. Point a wildcard DNS
record such as `*.pages.example.com` at the instance.

With [automatic HTTPS](configuration.md#automatic-https-with-acme), Vole obtains
a certificate for each public site host on its first request. It does not obtain
wildcard certificates. With a TLS proxy, preserve the `Host` header so Vole can
select the requested site; see
[Running behind a proxy](configuration.md#running-behind-a-proxy).

Use a separate registrable domain for untrusted sites—for example,
`pages.example.net` when the forge is `forge.example.com`. A subdomain such as
`pages.example.com` is same-site with the forge and shares browser security
assumptions. See [Same-site risk](#same-site-risk).

## Publish a build directory

From a repository clone, build the site and deploy the output directory:

```sh
npm run build
vole pages deploy dist
vole pages status
```

`deploy` replaces the configured site branch with the files in `dist/`. A file
removed from the build disappears from the site. Publishing identical files does
not create another change.

Preview or remove a deployment:

```sh
vole pages deploy dist --dry-run
vole pages unpublish
```

If the instance uses a branch other than `pages`, pass
`--branch <branch>` to each command.

Dotfiles including `.nojekyll` and `.well-known/` are published. Vole skips
`.git` and symbolic links so deployment cannot include files outside the chosen
build directory.

## Publish with Git

You can push the branch without the Vole CLI:

```sh
git switch --orphan pages
printf '<h1>Hello</h1>\n' > index.html
git add index.html
git commit -m "Publish the site"
git push origin pages
```

Pushing the site branch by hand needs the `runner` or `maintainer` role; a
read-only or contributor account cannot publish it. For a repository named
`demo`, the site is then `https://demo.pages.example.com/` when sites and TLS are
configured.

A workflow can deploy its build output instead, using a runner account that holds
the `runner` role. See [Publish a website](workflows.md#publish-a-website); Vole
rejects an older run that would roll back a newer branch.

## Serving behavior

- A directory serves its `index.html`; a directory URL without a trailing slash
  redirects to the slash form.
- The file's Git hash supplies its `ETag`, and the commit time supplies
  `Last-Modified`, allowing `304` responses for unchanged files.
- Vole checks branch and visibility changes once per second.
- Only public repositories have public sites. A private repository's site returns
  `404`; there is no browser sign-in on a site host.
- The repository header links to the site only after the configured branch exists
  and the repository is public.

## Same-site risk

Hosted sites contain author-controlled content on host names you control. When
the forge and sites share a registrable domain, a malicious site is same-site
with the forge. It can participate in top-level navigations that carry
`SameSite=Lax` cookies, attempt window or frame interactions, and benefit from
any future domain-wide cookie.

Vole's CSRF tokens, `Cross-Origin-Opener-Policy`, and frame rules provide
additional boundaries, but a separate registrable domain removes the underlying
same-site relationship. Use one whenever site publishers are not as trusted as
the forge itself.

## Next

- [Workflows](workflows.md#publish-a-website) — deploy from CI.
- [Releases](releases.md) — distribute versioned files rather than a live site.
- [Configuration](configuration.md) — configure the instance's public origin and
  TLS.
