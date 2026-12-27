package web

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestNumberAliasResolvesNumbersAndDurableIDs(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	issueID := loadIssueID(t, m)
	head := seedCommit(t, f, m)
	req := seedRequest(t, f, m, head)

	cases := []struct {
		name string
		ref  string
		want string
	}{
		{name: "issue ulid", ref: issueID, want: "/demo/issues/" + issueID},
		{name: "issue lowercase ulid", ref: strings.ToLower(issueID), want: "/demo/issues/" + issueID},
		{name: "request ulid", ref: req.ID, want: "/demo/changes/" + req.ID},
	}
	// Number aliases use the shared creation sequence; resolve them from the
	// index so the test does not hard-code a history-specific number.
	nums, err := f.web.Index.Numbers(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n := nums[issueID]; n > 0 {
		cases = append(cases, struct {
			name string
			ref  string
			want string
		}{name: "issue number", ref: "#" + strconv.Itoa(n), want: "/demo/issues/" + issueID})
	}
	if n := nums[req.ID]; n > 0 {
		cases = append(cases, struct {
			name string
			ref  string
			want string
		}{name: "request number", ref: strconv.Itoa(n), want: "/demo/changes/" + req.ID})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rw := f.do(t, "", f.web.NumberAlias, "GET", "/demo/n/"+tc.ref, nil,
				map[string]string{"name": "demo", "num": tc.ref})
			if rw.Code != http.StatusSeeOther || rw.Header().Get("Location") != tc.want {
				t.Fatalf("NumberAlias(%q) = %d %q, want 303 %q", tc.ref, rw.Code, rw.Header().Get("Location"), tc.want)
			}
		})
	}
	for _, bad := range []string{"not-a-number", "01M5JR2JK29KKMAA1T9MDNTPE9"} {
		rw := f.do(t, "", f.web.NumberAlias, "GET", "/demo/n/"+bad, nil,
			map[string]string{"name": "demo", "num": bad})
		if rw.Code != http.StatusNotFound {
			t.Errorf("NumberAlias(%q) = %d, want 404", bad, rw.Code)
		}
	}
}
