package web

import "testing"

func TestPaginateClampsToTheFeed(t *testing.T) {
	events := make([]activityEvent, 120)

	page, p := paginate(events, 1, 50, instanceActivityURL(""), "Activity pages")
	if len(page) != 50 || p.Page != 1 || p.Pages != 3 || p.From != 1 || p.To != 50 {
		t.Fatalf("page 1 = len %d, %+v", len(page), p)
	}
	if p.PrevURL != "" || p.NextURL != "/-/activity?page=2" {
		t.Fatalf("page 1 links = %q, %q", p.PrevURL, p.NextURL)
	}
	page, p = paginate(events, 2, 50, instanceActivityURL(""), "Activity pages")
	if len(page) != 50 || p.PrevURL != "/-/activity" || p.NextURL != "/-/activity?page=3" {
		t.Fatalf("page 2 = len %d, %+v", len(page), p)
	}
	page, p = paginate(events, 3, 50, instanceActivityURL(""), "Activity pages")
	if len(page) != 20 || p.PrevURL != "/-/activity?page=2" || p.NextURL != "" {
		t.Fatalf("page 3 = len %d, %+v", len(page), p)
	}
	if _, p = paginate(events, 99, 50, instanceActivityURL(""), "Activity pages"); p.Page != 3 {
		t.Fatalf("page 99 clamped to %d, want 3", p.Page)
	}
	if _, p = paginate(events, 0, 50, instanceActivityURL(""), "Activity pages"); p.Page != 1 {
		t.Fatalf("page 0 clamped to %d, want 1", p.Page)
	}
	if page, p = paginate(nil, 4, 50, instanceActivityURL(""), "Activity pages"); page != nil || p.Page != 1 || p.Pages != 1 {
		t.Fatalf("empty feed = %v, %+v", page, p)
	}
	// A filtered feed keeps its filter in the page links: paging must not
	// silently widen what the reader asked for.
	if _, p = paginate(events, 1, 50, instanceActivityURL("issue"), "Activity pages"); p.NextURL != "/-/activity?kind=issue&page=2" {
		t.Fatalf("filtered next URL = %q", p.NextURL)
	}
	// A page size below one is treated as one rather than dividing by zero.
	if page, _ = paginate(events, 1, 0, instanceActivityURL(""), "Activity pages"); len(page) != 1 {
		t.Fatalf("perPage 0 returned %d events, want 1", len(page))
	}
}

func TestPageSection(t *testing.T) {
	cases := map[string]string{
		"/":               "home",
		"/demo":           "repos",
		"/demo/issues":    "repos",
		"/-/activity":     "activity",
		"/-/repos/new":    "repos",
		"/-/users":        "admin",
		"/-/users/keenan": "admin",
		"/-/admin":        "admin",
		"/-/u":            "people",
		"/-/u/keenan":     "people",
		"/-/account":      "account",
		"/-/login":        "",
		"/-/status":       "admin",
	}
	for path, want := range cases {
		if got := pageSection(path); got != want {
			t.Errorf("pageSection(%q) = %q, want %q", path, got, want)
		}
	}
}
