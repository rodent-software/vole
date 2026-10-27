---
author: keenan
created: 2026-10-27T06:05:47Z
reply_to: ""
---
Implemented in #01M5XZDTV4R3EE44RA8P9BGRG4.

One correction to the numbers above: the 10.8 KB minified file is a jsDelivr
artifact, not something upstream publishes. The 1.9.3 npm tarball ships only
`dist/confetti.browser.js` at 24.9 KB raw / 6.9 KB gzipped, and that is what is
vendored (sha512 verified against the registry's `dist.integrity`).

That is why the lazy load is load-bearing rather than a nicety: `Static()` has no
gzip middleware, so anything in the page shell costs every page load its full
24.9 KB. Fetched only on the `?merged=1` redirect, it costs one reader once.

`useWorker` is left off, so no `blob:` worker is created and `default-src` needs no
relaxation; `disableForReducedMotion` is on.
