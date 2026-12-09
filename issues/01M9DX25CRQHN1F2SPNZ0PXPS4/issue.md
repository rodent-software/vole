---
title: "P2: The runs page draws the could-not-run count as an error banner"
state: closed
author: keenan
created: 2026-12-09T17:19:18Z
labels:
  - bug
  - p2
  - web
assignees:
  - keenan
---
## What happens

On a repository's Runs tab, a red banner appears above the repository header
containing a bare number — the count of runs in the `could not run` state.

Reproduced on `vole` itself, which has 12 such runs: the banner reads `12`.

## Why

`runsListView` (`server/web/runs.go`) embeds `Page` and also declares its own
field:

```go
type runsListView struct {
	Page
	...
	Error    int   // count of runs whose status is runs.StatusError
```

The embedded `Page.Error` (`server/web/page.go`) is the string the site-wide
flash in `chrome.html` renders:

```html
{{if .Error}}<div class="flash bad">{{.Error}}</div>{{end}}
```

The outer `Error int` shadows it, so the runs page resolves `.Error` to the
count. A non-zero int is truthy for `{{if}}`, so the count is drawn as an error
message. Two consequences:

- The banner appears only on repositories that have at least one run in the
  `error` state, which is why it looks intermittent.
- The runs page cannot show a real `Page.Error` message at all while the field
  shadows it.

`runsListView.Error` is the only non-string `Error` field in `server/web`, so
this is the only page it affects.

## Fix

Rename the count so it stops shadowing the embedded field — `Error` →
`ErrorCount` in `server/web/runs.go`, `server/web/templates/runs.html` (the
`Could not run` chip), and `server/web/runs_template_test.go` — and make the
runs template test assert that a page with a non-zero `could not run` count
carries no `flash bad` block. The existing test data already sets the count to
1, so it would have caught the shadowing had it looked for the banner.
