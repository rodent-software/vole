package web

import (
	"strings"
	"testing"

	"rodent.software/vole/core/git"
	"rodent.software/vole/metadata"
)

// The detail panel carries one consolidated status at the top, with the same
// words as the list. A conflict is condensed to a sentence rather than listing
// every path.
func TestRequestDetailShowsConsolidatedConflictStatus(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	if err := m.Git().UpdateRef("refs/heads/feature", head); err != nil {
		t.Fatal(err)
	}
	featureHead, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Feature\n")
		return nil
	}, "feature edit", "alice")
	if err != nil {
		t.Fatal(err)
	}
	req := seedRequest(t, f, m, featureHead)
	if _, err := git.CommitFiles(m.Git(), "refs/heads/main", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Main\n")
		return nil
	}, "main edit", "alice"); err != nil {
		t.Fatal(err)
	}
	rw := f.do(t, "", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	body := rw.Body.String()
	if rw.Code != 200 {
		t.Fatalf("RequestView = %d: %s", rw.Code, body)
	}
	if !strings.Contains(body, `id="request-status"`) ||
		!strings.Contains(body, `row-status conflict`) ||
		!strings.Contains(body, "Merge conflict") ||
		!strings.Contains(body, "This branch conflicts with main.") {
		t.Fatalf("request page is missing the consolidated conflict status: %s", body)
	}
	if strings.Contains(body, "no longer merges into") || strings.Contains(body, "<code>README.md</code>") {
		t.Fatalf("request page still lists conflicting paths in the status: %s", body)
	}
	live := f.do(t, "", f.web.RequestLive, "GET", "/demo/changes/"+req.ID+"/live", nil,
		map[string]string{"name": "demo", "id": req.ID})
	if live.Code != 200 || !strings.Contains(live.Body.String(), `id="request-status" class="request-status" hx-swap-oob="outerHTML"`) {
		t.Fatalf("live update did not refresh the status: %d %s", live.Code, live.Body)
	}

	// A closed request reads as closed even while the branch would conflict.
	if _, err := metadata.SetRequestState(m.Git(), req.ID, "closed", "root"); err != nil {
		t.Fatal(err)
	}
	rw = f.do(t, "", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != 200 || !strings.Contains(rw.Body.String(), "Closed") {
		t.Fatalf("closed request status = %d: %s", rw.Code, rw.Body)
	}
}
