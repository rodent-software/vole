---
author: keenan
created: 2026-10-27T20:44:24Z
reply_to: ""
---
Branch rebuilt onto `main`. The first version of this branch was created while the
config/deployment change (#49) was checked out, so it carried all of #49 in its
head — the diff here was 34 files and 1400 lines instead of seven files. It is now
7416cab? no: 6416cab, parent 13cff33, and the change is exactly:

    server/web/static/logo.png        (new, 128x128)
    server/web/static/favicon-32.png  (new)
    server/web/static/favicon-16.png  (new)
    server/web/static/favicon.svg     (deleted)
    server/web/templates/chrome.html
    server/web/static/vole.css
    server/ui_test.go

Nothing else. `verify` passes on it (format, vet, build, govulncheck, packaging,
links, race tests), so the two open requests are independent and can land in
either order.
