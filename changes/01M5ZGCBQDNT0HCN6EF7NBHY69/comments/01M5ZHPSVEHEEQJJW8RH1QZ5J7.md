---
author: keenan
created: 2026-10-27T20:44:24Z
reply_to: ""
---
Branch rebuilt onto `main`. The first version of this branch was created while the
config/deployment change (#49) was checked out, so its head carried all of #49: the
diff here was 34 files and 1400 lines instead of seven. It is now 6416cab, on top of
13cff33, and the change is exactly:

    server/web/static/logo.png        (new, 128x128)
    server/web/static/favicon-32.png  (new)
    server/web/static/favicon-16.png  (new)
    server/web/static/favicon.svg     (deleted)
    server/web/templates/chrome.html
    server/web/static/vole.css
    server/ui_test.go

`verify` passes on it (format, vet, build, govulncheck, packaging, links, race
tests), so #49 and this are independent and can land in either order.
