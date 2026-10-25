package server_test

import (
	"net/url"
	"strings"
	"testing"
)

func TestActivityShowsStateChangesAndFilters(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.publish(f.repo)
	f.addWriter(t)

	work := workRepo(t, map[string]string{"README.md": "# activity\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}

	const closedID = "01M5JR2JK29KKMAA1T9MDNTPF1"
	const assignedID = "01M5JR2JK29KKMAA1T9MDNTPF2"
	files := issueFiles(closedID, "Closed then reopened", "body\n")
	files["issues/"+assignedID+"/issue.md"] = issueFile(
		"Assigned issue", "keenan", "open", "2026-10-22T21:01:00Z", []string{"bug"}, "assigned body\n", "wilbur",
	)
	issues := f.issuesRepo(t, files)
	if _, errs, err := f.git(issues, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("issues push: %s", errs)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	for _, state := range []string{"closed", "open"} {
		resp, _ := f.browserPost(t, "/r/"+f.repo+"/issues/"+closedID+"/state", cookie, url.Values{
			"csrf": {sess.CSRF}, "state": {state},
		})
		if resp.StatusCode != 303 {
			t.Fatalf("set state %s = %d", state, resp.StatusCode)
		}
	}

	_, body := f.get("/r/" + f.repo + "/activity?kind=issues")
	for _, want := range []string{"closed issue", "reopened issue", "Closed then reopened", "Assigned issue"} {
		if !strings.Contains(body, want) {
			t.Fatalf("activity does not show %q:\n%s", want, body)
		}
	}

	_, body = f.get("/r/" + f.repo + "/activity?kind=issues&actor=keenan")
	if !strings.Contains(body, "closed issue") || !strings.Contains(body, "Assigned issue") {
		t.Fatalf("actor filter dropped keenan's events:\n%s", body)
	}
	if _, body := f.get("/r/" + f.repo + "/activity?kind=issues&actor=wilbur"); strings.Contains(body, "Closed then reopened") {
		t.Fatalf("actor filter kept another account's events:\n%s", body)
	}

	_, body = f.get("/r/" + f.repo + "/activity?kind=issues&assignee=wilbur")
	if !strings.Contains(body, "Assigned issue") {
		t.Fatalf("assignee filter dropped the assigned issue:\n%s", body)
	}
	if strings.Contains(body, "Closed then reopened") {
		t.Fatalf("assignee filter kept an unassigned issue:\n%s", body)
	}
}
