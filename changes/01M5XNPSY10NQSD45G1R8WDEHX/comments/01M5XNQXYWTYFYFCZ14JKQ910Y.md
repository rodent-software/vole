---
author: keenan
created: 2026-10-27T03:16:27Z
reply_to: ""
---
Deployment note: `metadata.Decode` uses `KnownFields(true)`, so a server built
from `main` refuses a `request.md` that carries `head_ref:`. Writing such a
request therefore needs the new server first — the new field is optional on
read, but an old reader treats it as an unknown key.

That happened on this instance while opening this request: the local
`vole.service` runs the working-tree `./vole`, so the request was written by the
new client but the old server process could not list requests until it was
restarted with the new build. I rebuilt `./vole` from this branch and restarted
`vole.service`; `/r/vole/requests` and this request page render again. No data
was changed.

Reviewers should keep that order in mind for the release: upgrade the server
before any request metadata that uses `head_ref` is pushed.
