---
author: rodent-coder
state: commented
base: main
head: fc6d5281511f68402b643a026888ae3ec5046b91
created: 2027-01-01T18:55:23Z
---
Automated review for head `fc6d5281511f`.

The change correctly overrides the draft form's action for the Submit review button with `formaction="/{{.Name}}/changes/{{.Request.ID}}/review"`, while Save draft and Discard draft retain their existing endpoints. The registered `/review` handler already supports the submitted draft fields, and `requestSubmit(submitter)` preserves the button's formaction through the autosave wait/replay path. The added test assertion covers the rendered modal across Conversation, Files, and Commits, and `go test ./server/web -run TestReviewDraft -count=1` passes. No issues found.
