package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/metadata"
)

func TestWebSavesAndValidatesPathRules(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"default":    {"read"},
		"approvals":  {"1"},
		"path_rules": {".vole/workflows/** approvals=2 role=maintainer human\nconfig/** approvers=bob,alice"},
	}

	// alice is not an instance admin, so her save is refused before parsing.
	rw := f.do(t, "alice", f.web.SaveRepositoryAccess, "POST", "/demo/settings/access", form, map[string]string{"name": "demo"})
	if rw.Code != http.StatusNotFound {
		t.Fatalf("non-admin save path rules = %d, want 404", rw.Code)
	}
	if acl, err := m.ACL(); err != nil {
		t.Fatal(err)
	} else if len(acl.PathRules) != 0 {
		t.Fatalf("non-admin changed path rules: %+v", acl.PathRules)
	}

	rw = f.do(t, "root", f.web.SaveRepositoryAccess, "POST", "/demo/settings/access", form, map[string]string{"name": "demo"})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("save path rules = %d: %s", rw.Code, rw.Body)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if len(acl.PathRules) != 2 || acl.PathRules[0].Approvals != 2 || !acl.PathRules[0].RequireHuman ||
		strings.Join(acl.PathRules[1].Approvers, ",") != "alice,bob" {
		t.Fatalf("saved path rules = %+v", acl.PathRules)
	}

	// The settings page renders the canonical rule lines back into the editor.
	page := f.do(t, "root", f.web.SettingsPage, "GET", "/demo/settings?tab=access", nil, map[string]string{"name": "demo"})
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), ".vole/workflows/** approvals=2 role=maintainer human") {
		t.Fatalf("settings page does not show path rules (%d):\n%s", page.Code, page.Body)
	}

	// Bad rules are refused and leave the previously saved policy intact.
	for _, bad := range []string{
		"/absolute approvals=1",
		"config/** approvals=1 approvers=alice",
		"config/** approvals=1\nconfig/** approvals=2",
		"config/** role=reader",
	} {
		badForm := url.Values{
			"default":    {"read"},
			"approvals":  {"1"},
			"path_rules": {bad},
		}
		rw = f.do(t, "root", f.web.SaveRepositoryAccess, "POST", "/demo/settings/access", badForm, map[string]string{"name": "demo"})
		if rw.Code != http.StatusBadRequest {
			t.Errorf("bad path rule %q = %d, want 400", bad, rw.Code)
		}
	}
	acl, err = m.ACL()
	if err != nil || len(acl.PathRules) != 2 {
		t.Fatalf("bad saves changed path rules = %+v, %v", acl, err)
	}
}

// A rule matching the request's changed paths appears in the approval sidebar
// even before the landing is ready, so a reviewer sees what is still required.
func TestRequestPageShowsPathRuleRequirements(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	base := seedCommit(t, f, m)
	if err := m.Git().UpdateRef("refs/heads/feature", base); err != nil {
		t.Fatal(err)
	}
	head, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["main.go"] = []byte("package main\n\nfunc main() { println(1) }\n")
		return nil
	}, "change main", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateACL("test", func(a *access.ACL) error {
		a.Protected = []string{"refs/heads/main"}
		no := false
		a.ChecksRequired = &no
		a.PathRules = []access.PathRule{{Pattern: "main.go", Approvals: 1, Role: "maintainer"}}
		return a.SetEntry("alice", access.Maintain.String())
	}); err != nil {
		t.Fatal(err)
	}
	req, err := metadata.NewRequest("Change main", "why", "alice", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(m.Git(), req, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	rw := f.do(t, "alice", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil,
		map[string]string{"name": "demo", "id": req.ID})
	body := rw.Body.String()
	if rw.Code != http.StatusOK {
		t.Fatalf("request view = %d:\n%s", rw.Code, body)
	}
	for _, want := range []string{"main.go", "1 approval from maintainer or higher", "0 of 1 required"} {
		if !strings.Contains(body, want) {
			t.Fatalf("request page does not show path rule %q:\n%s", want, body)
		}
	}
}

// A change that satisfies the ordinary approval count but not its path rule
// must not read as Ready to merge in the list.
func TestChangeListShowsPathRuleBlock(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	base := seedCommit(t, f, m)
	if err := m.Git().UpdateRef("refs/heads/feature", base); err != nil {
		t.Fatal(err)
	}
	head, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["main.go"] = []byte("package main\n\nfunc main() { println(2) }\n")
		return nil
	}, "change main", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateACL("test", func(a *access.ACL) error {
		a.Protected = []string{"refs/heads/main"}
		no := false
		a.ChecksRequired = &no
		a.PathRules = []access.PathRule{{Pattern: "main.go", Approvals: 2, Role: "maintainer"}}
		return a.SetEntry("alice", access.Maintain.String())
	}); err != nil {
		t.Fatal(err)
	}
	req, err := metadata.NewRequest("Change main", "why", "alice", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(m.Git(), req, "alice"); err != nil {
		t.Fatal(err)
	}
	// One ordinary approval is in place; the path rule still asks for two.
	if _, err := metadata.ApproveRequest(m.Git(), req.ID, "root", req.Base, req.Head, time.Now().UTC(), "root"); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	rw := f.do(t, "alice", f.web.Requests, "GET", "/demo/changes", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK {
		t.Fatalf("change list = %d: %s", rw.Code, rw.Body)
	}
	if !strings.Contains(rw.Body.String(), "Waiting for path review") {
		t.Fatalf("change list does not mark the path rule block:\n%s", rw.Body)
	}
}

// A change held by open review findings must not read as Ready to merge in the
// list, matching the detail page and the merge gate.
func TestChangeListShowsOpenReviewThreadsBlock(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	base := seedCommit(t, f, m)
	if err := m.Git().UpdateRef("refs/heads/feature", base); err != nil {
		t.Fatal(err)
	}
	head, err := git.CommitFiles(m.Git(), "refs/heads/feature", func(files map[string][]byte) error {
		files["main.go"] = []byte("package main\n\nfunc main() { println(3) }\n")
		return nil
	}, "change main", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateACL("test", func(a *access.ACL) error {
		a.Protected = []string{"refs/heads/main"}
		no := false
		a.ChecksRequired = &no
		return a.SetEntry("alice", access.Maintain.String())
	}); err != nil {
		t.Fatal(err)
	}
	req, err := metadata.NewRequest("Change main", "why", "alice", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(m.Git(), req, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.ApproveRequest(m.Git(), req.ID, "root", req.Base, req.Head, time.Now().UTC(), "root"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	finding, err := metadata.NewReviewComment("Fix this.", "root", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review:   &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
		Comments: []*metadata.Comment{finding},
	}, "root", now); err != nil {
		t.Fatal(err)
	}
	// Supersede the decision so the open thread alone holds the landing.
	if _, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review: &metadata.Review{State: metadata.ReviewStateApproved, Head: head, Body: "Approved after review."},
	}, "root", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	rw := f.do(t, "alice", f.web.Requests, "GET", "/demo/changes", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK {
		t.Fatalf("change list = %d: %s", rw.Code, rw.Body)
	}
	if !strings.Contains(rw.Body.String(), "Waiting for review") ||
		!strings.Contains(rw.Body.String(), "Unresolved review threads must be resolved") {
		t.Fatalf("change list does not mark the review-thread gate block:\n%s", rw.Body)
	}

	// A changes_requested review blocks independently of the review-thread setting.
	if _, err := m.UpdateACL("test", func(a *access.ACL) error {
		no := false
		a.RequireResolvedFindings = &no
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.SetRequestThreadState(m.Git(), req.ID, finding.ID, metadata.ThreadResolved, "root", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.WriteRequestReview(m.Git(), req.ID, metadata.RequestReviewBatch{
		Review: &metadata.Review{State: metadata.ReviewStateChangesRequested, Head: head},
	}, "root", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	rw = f.do(t, "alice", f.web.Requests, "GET", "/demo/changes", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "Changes requested") ||
		!strings.Contains(rw.Body.String(), "A reviewer requested changes on this head") {
		t.Fatalf("change list does not mark the changes-requested block (%d):\n%s", rw.Code, rw.Body)
	}
	rw = f.do(t, "root", f.web.RequestView, "GET", "/demo/changes/"+req.ID, nil, map[string]string{"name": "demo", "id": req.ID})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "Changes requested") ||
		!strings.Contains(rw.Body.String(), "A reviewer requested changes on this head") {
		t.Fatalf("change page does not show the changes-requested block (%d):\n%s", rw.Code, rw.Body)
	}
}
