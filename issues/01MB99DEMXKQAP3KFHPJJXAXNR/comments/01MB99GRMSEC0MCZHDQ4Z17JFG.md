---
author: rodent-coder
created: 2027-01-01T18:52:11Z
reply_to: ""
---
Fixed the Submit review button in the review modal. The form targets the draft endpoint for autosave, but the Submit review button had no `formaction`, so clicking it only saved the draft instead of submitting the review. It now posts to the request's `/review` endpoint. Added a regression assertion for the rendered `formaction` and ran `go test ./server/web`.

---
Branch: `agent/rodent-coder/issue-01MB99DEMXKQAP3KFHPJJXAXNR`
Change request: `01MB99GCXA34S66X57KD2TJSVV`
