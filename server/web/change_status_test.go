package web

// The change list shows one status per row. These tests pin the words and the
// order that decides which answer wins when several are true at once.

import (
	"strings"
	"testing"
)

func TestChangeStatusSaysWhereTheChangeIs(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		state       string
		current     int
		required    int
		checks      changeChecks
		ciHeld      string
		conflict    string
		wantKey     string
		wantLabel   string
		wantNoteHas string
	}{
		{
			name: "merged", state: "merged", required: 1,
			wantKey: "merged", wantLabel: "Merged", wantNoteHas: "landed",
		},
		{
			name: "closed", state: "closed", required: 1,
			wantKey: "closed", wantLabel: "Closed", wantNoteHas: "without merging",
		},
		{
			name: "a held contributor tip comes first", state: "open", required: 1,
			checks: changeChecks{Pending: true}, ciHeld: "contrib/alice/fix",
			wantKey: "waiting", wantLabel: "Waiting on CI approval",
			wantNoteHas: "contrib/alice/fix",
		},
		{
			name: "a failure beats the queue", state: "open", required: 1,
			checks:  changeChecks{Failed: true, Pending: true},
			wantKey: "failed", wantLabel: "CI failed",
		},
		{
			name: "running jobs are a wait", state: "open", required: 1,
			checks:  changeChecks{Pending: true},
			wantKey: "waiting", wantLabel: "Waiting on CI jobs",
		},
		{
			// A runner that could not start a job is not a verdict about the commit,
			// so the list must not read as "CI failed" (see issue #246).
			name: "a job that never started is not a failure", state: "open", required: 1,
			checks:  changeChecks{Broken: true},
			wantKey: "waiting", wantLabel: "CI could not run",
			wantNoteHas: "nothing was tested",
		},
		{
			name: "a real failure still outranks a job that never started", state: "open", required: 1,
			checks:  changeChecks{Failed: true, Broken: true},
			wantKey: "failed", wantLabel: "CI failed",
		},
		{
			name: "review after the checks", state: "open", current: 0, required: 2,
			wantKey: "review", wantLabel: "Waiting for review",
			wantNoteHas: "0 of 2 required approvals",
		},
		{
			name: "a conflict outranks the approval", state: "open", current: 1, required: 1,
			conflict: "main",
			wantKey:  "conflict", wantLabel: "Merge conflict", wantNoteHas: "main",
		},
		{
			name: "approved", state: "open", current: 1, required: 1,
			wantKey: "ready", wantLabel: "Ready to merge", wantNoteHas: "required approvals are in",
		},
		{
			name: "no review required", state: "open", required: 0,
			wantKey: "ready", wantLabel: "Ready to merge", wantNoteHas: "No approval is required",
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := changeStatusFor(tc.state, "main", tc.current, tc.required, tc.checks, tc.ciHeld, tc.conflict)
			if got.Key != tc.wantKey || got.Label != tc.wantLabel {
				t.Fatalf("status = %q %q, want %q %q", got.Key, got.Label, tc.wantKey, tc.wantLabel)
			}
			if got.Icon == "" {
				t.Fatal("status has no icon")
			}
			if tc.wantNoteHas != "" && !strings.Contains(got.Note, tc.wantNoteHas) {
				t.Fatalf("note %q does not mention %q", got.Note, tc.wantNoteHas)
			}
		})
	}
}
