package server_test

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestEntityIDPrefixRoutesRedirectToCanonicalURLs(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	feature, head := f.cloneWithChange(t, map[string]string{"readme.md": "v2\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	const (
		issueA = "01M5JR2JK29KKMAA1T9MDNTPE1"
		issueB = "01M5ZZZZK29KKMAA1T9MDNTPE2"
		reqID  = "01M6YR2JK29KKMAA1T9MDNTR01"
	)
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"issues/" + issueA + "/issue.md":  issueFile("First issue", "keenan", "open", "2026-10-22T21:00:00Z", nil, "body\n"),
		"issues/" + issueB + "/issue.md":  issueFile("Second issue", "keenan", "open", "2026-10-22T21:01:00Z", nil, "body\n"),
		"changes/" + reqID + "/change.md": requestMeta("main", head, "wilbur"),
	}, "seed entities"); err != nil {
		t.Fatalf("seed entities: %v", err)
	}

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	get := func(path string) (int, string, string) {
		t.Helper()
		resp, err := client.Get(f.http.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Location"), string(body)
	}
	redirect := func(path, want string) {
		t.Helper()
		code, loc, body := get(path)
		if code != http.StatusSeeOther || loc != want {
			t.Fatalf("GET %s = %d %q, want 303 %q\n%s", path, code, loc, want, body)
		}
	}
	baseURL := "/" + f.repo

	// Unique prefixes of both entity kinds redirect to their canonical pages,
	// including lower-case typed IDs and tab suffixes.
	redirect(baseURL+"/issues/01M5JR2J", baseURL+"/issues/"+issueA)
	redirect(baseURL+"/issues/01m5jr2j", baseURL+"/issues/"+issueA)
	redirect(baseURL+"/issues/01M5JR2J/edit", baseURL+"/issues/"+issueA+"/edit")
	redirect(baseURL+"/changes/01M6YR2J", baseURL+"/changes/"+reqID)
	redirect(baseURL+"/changes/01m6yr2j/files", baseURL+"/changes/"+reqID+"/files")
	redirect(baseURL+"/changes/"+strings.ToLower(reqID), baseURL+"/changes/"+reqID)

	// A shared prefix is ambiguous, a prefix for the other kind is not a match,
	// and malformed prefixes are ordinary 404s.
	for _, path := range []string{
		baseURL + "/issues/01M5", // shared by issueA and issueB
		baseURL + "/changes/01M5JR2J",
		baseURL + "/issues/01M6YR2J",
		baseURL + "/issues/01M",
		baseURL + "/changes/01M5%25",
	} {
		if code, loc, body := get(path); code != http.StatusNotFound || loc != "" {
			t.Errorf("GET %s = %d %q, want 404\n%s", path, code, loc, body)
		}
	}
	if code, _, body := get(baseURL + "/issues/" + issueA); code != http.StatusOK || !strings.Contains(body, "First issue") {
		t.Fatalf("canonical issue page = %d\n%s", code, body)
	}
	if code, _, body := get(baseURL + "/changes/" + reqID); code != http.StatusOK || !strings.Contains(body, "Land the feature") {
		t.Fatalf("canonical change page = %d\n%s", code, body)
	}

	// Writes accept a prefix too: the wrapper resolves the path value before the
	// handler mutates the issue, so the write lands on the full ULID.
	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, baseURL+"/issues/01M5JR2J/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"closed"},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != baseURL+"/issues/"+issueA {
		t.Fatalf("prefix state write = %d %q\n%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	if _, page := f.browserGet(t, baseURL+"/issues/"+issueA, cookie); !strings.Contains(page, `class="state closed"`) {
		t.Fatalf("prefix write did not close the issue:\n%s", page)
	}
}
