package server_test

// A release is a tag, so its feed event is not announced by a metadata commit.
// Both paths that create a tag must refresh the feed: a push (post-receive) and
// the browser's release form (which writes the tag on the server directly).

import (
	"net/url"
	"strings"
	"testing"
)

func TestActivityShowsAReleasePushedAsATag(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"README.md": "# release\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	runGit(t, work, "tag", "-a", "v1.0.0", "-m", "first release\n")
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "v1.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}

	_, body := f.get("/r/" + f.repo + "/activity")
	if !strings.Contains(body, "released") || !strings.Contains(body, "v1.0.0") {
		t.Fatalf("the pushed tag is not in the activity feed:\n%s", body)
	}
}

func TestActivityShowsAReleaseCreatedInTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"README.md": "# release\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/r/"+f.repo+"/releases", cookie, url.Values{
		"csrf": {sess.CSRF}, "tag": {"v2.0.0"}, "target": {"main"},
		"notes": {"second release\n"},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("create release: %d\n%s", resp.StatusCode, body)
	}
	// The write refreshes the release events before it answers, so the feed is
	// current on the next read.
	_, body = f.get("/r/" + f.repo + "/activity")
	if !strings.Contains(body, "released") || !strings.Contains(body, "v2.0.0") {
		t.Fatalf("the browser release is not in the activity feed:\n%s", body)
	}
}
