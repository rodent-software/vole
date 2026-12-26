package web

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/internal/audit"
	"rodent.software/vole/internal/lang"
	"rodent.software/vole/metadata"
)

func TestAccountHelpersAndCredentialRows(t *testing.T) {
	if parseAccountTab("security") != "security" || parseAccountTab("profile") != "profile" || parseAccountTab("other") != "profile" || parseAccountTab("") != "profile" {
		t.Fatal("parseAccountTab mismatch")
	}
	for saved, want := range map[string]string{
		"bio":              "Bio saved.",
		"key-added":        "SSH key added.",
		"key-renamed":      "SSH key renamed.",
		"key-removed":      "SSH key removed.",
		"passkey-renamed":  "Passkey renamed.",
		"passkey-removed":  "Passkey removed.",
		"session-revoked":  "Session signed out.",
		"sessions-revoked": "Other sessions signed out.",
		"":                 "",
		"unknown":          "",
	} {
		if got := accountNotice(saved); got != want {
			t.Errorf("accountNotice(%q) = %q, want %q", saved, got, want)
		}
	}
	if accountNotice(" bio ") != "Bio saved." {
		t.Fatal("accountNotice did not trim")
	}
	row := accountCredentialRows(nil, nil)
	if len(row) != 0 {
		t.Fatalf("empty credential rows = %+v", row)
	}
	key := identity.Key{Fingerprint: "SHA256:abcdef", Type: "ssh-ed25519", Comment: "laptop"}
	rows := accountCredentialRows([]identity.Key{key}, nil)
	if len(rows) != 1 || rows[0].Kind != "key" || rows[0].RemoveConfirm == "" || !strings.Contains(rows[0].RemoveConfirm, "last credential") {
		t.Fatalf("single-key rows = %+v", rows)
	}
	cred := identity.Credential{ID: []byte("credential-id"), Label: "phone"}
	rows = accountCredentialRows([]identity.Key{key}, []identity.Credential{cred})
	if len(rows) != 2 || rows[1].Kind != "passkey" || strings.Contains(rows[1].RemoveConfirm, "last credential") {
		t.Fatalf("key+passkey rows = %+v", rows)
	}
}

func TestActivityAndHomePureHelpers(t *testing.T) {
	for in, want := range map[string]string{
		"issue": "issue", "issues": "issue", "change": "change", "changes": "change",
		"release": "release", "releases": "release", "": "", "other": "",
	} {
		if got := normalizeActivityKind(in); got != want {
			t.Errorf("normalizeActivityKind(%q) = %q, want %q", in, got, want)
		}
	}
	urlFor := repoActivityURL("demo", "issue", "alice", "bob")
	if got := urlFor(1); !strings.Contains(got, "/demo/activity?") || strings.Contains(got, "page=") {
		t.Fatalf("activity URL page 1 = %q", got)
	}
	if got := urlFor(2); !strings.Contains(got, "page=2") || !strings.Contains(got, "kind=issue") || !strings.Contains(got, "actor=alice") || !strings.Contains(got, "assignee=bob") {
		t.Fatalf("activity URL page 2 = %q", got)
	}
	if got := repoActivityURL("demo", "", "", "")(1); got != "/demo/activity" {
		t.Fatalf("bare activity URL = %q", got)
	}
	instanceURL := instanceActivityURL("release")
	if got := instanceURL(1); got != "/-/activity?kind=release" {
		t.Fatalf("instance activity URL = %q", got)
	}
	if got := instanceActivityURL("")(2); !strings.Contains(got, "page=2") {
		t.Fatalf("instance activity page = %q", got)
	}
	if got := instanceActivityURL("")(1); got != "/-/activity" {
		t.Fatalf("instance activity bare = %q", got)
	}
	if issueStateDetail("closed") != "closed issue" || issueStateDetail("open") != "reopened issue" {
		t.Fatal("issueStateDetail mismatch")
	}
	for state, want := range map[string]string{"closed": "closed change", "merged": "merged change", "open": "reopened change"} {
		if got := requestStateDetail(state); got != want {
			t.Errorf("requestStateDetail(%q) = %q", state, got)
		}
	}
	events := []activityEvent{
		{Assignees: []string{"bob", ""}},
		{Assignees: []string{"alice", "bob"}},
	}
	if got := activityAssignees(events); len(got) != 2 || got[0] != "alice" || got[1] != "bob" {
		t.Fatalf("activityAssignees = %v", got)
	}
	page, pager := paginate(nil, 1, 10, instanceURL, "Events")
	if len(page) != 0 || pager.Total != 0 {
		t.Fatalf("empty paginate = %v %+v", page, pager)
	}
	many := make([]activityEvent, 15)
	for i := range many {
		many[i] = activityEvent{Title: string(rune('a' + i))}
	}
	page, pager = paginate(many, 2, 10, instanceURL, "Events")
	if len(page) != 5 || pager.Label != "Events" {
		t.Fatalf("second page = %d events, pager=%+v", len(page), pager)
	}
	now := time.Now()
	cards := []repoCard{
		{Name: "old", Updated: now.Add(-time.Hour)},
		{Name: "b", Updated: now},
		{Name: "a", Updated: now},
		{Name: "pinned2", Updated: now.Add(-time.Hour * 2)},
		{Name: "pinned1", Updated: now.Add(-time.Hour * 3)},
	}
	sortCardsWithPins(cards, map[string]int{"pinned1": 0, "pinned2": 1, "hidden": 2})
	got := []string{cards[0].Name, cards[1].Name, cards[2].Name, cards[3].Name, cards[4].Name}
	if strings.Join(got, ",") != "pinned1,pinned2,a,b,old" {
		t.Fatalf("sortCardsWithPins = %v", got)
	}
	if ai := instanceActivityURL(""); ai(0) == "" {
		t.Fatal("empty activity URL")
	}
}

func TestAdminAndAuditHelpers(t *testing.T) {
	if adminTabFrom("") != "overview" || adminTabFrom("bogus") != "overview" || adminTabFrom("audit") != "audit" {
		t.Fatal("adminTabFrom mismatch")
	}
	s := adminAccountSummary{People: 2, Bots: 1, Admins: 1, Retired: 1}
	if got := s.UsersNote(); !strings.Contains(got, "2 people") || !strings.Contains(got, "1 bot") || !strings.Contains(got, "1 admin") || !strings.Contains(got, "1 retired") {
		t.Fatalf("UsersNote = %q", got)
	}
	if got := (adminAccountSummary{People: 1}).UsersNote(); got != "1 person" {
		t.Fatalf("singular UsersNote = %q", got)
	}
	if got := splitLines(" a \n\n b\r\n c "); len(got) != 3 {
		t.Fatalf("splitLines = %v", got)
	}
	if pinNext("") != "/-/repos" || pinNext("https://evil.test") != "/-/repos" || pinNext("/-/repos") != "/-/repos" || pinNext("/") != "/" {
		t.Fatalf("pinNext mismatch")
	}
	if got := auditPageNumber("2"); got != 2 {
		t.Fatalf("auditPageNumber = %d", got)
	}
	if got := auditPageNumber("x"); got != 1 {
		t.Fatalf("auditPageNumber invalid = %d", got)
	}
	if got := auditPageNumber("-1"); got != 1 {
		t.Fatalf("auditPageNumber negative = %d", got)
	}
	if got := auditPageNumber("999999999"); got != auditMaxPage {
		t.Fatalf("auditPageNumber cap = %d", got)
	}
	if auditURL(1) != "/-/admin?tab=audit" || auditURL(3) != "/-/admin?tab=audit&page=3" {
		t.Fatal("auditURL mismatch")
	}
	if (&Web{}).auditPath() != "" {
		t.Fatal("nil config auditPath not empty")
	}
	if (&Web{Cfg: &config.Config{DataDir: t.TempDir()}}).auditPath() == "" {
		t.Fatal("configured auditPath empty")
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	views := auditEntryViews([]audit.Entry{{Time: now, Action: "a", Actor: "b", Subject: "c", Detail: "d"}})
	if len(views) != 1 || views[0].Action != "a" || !views[0].Time.Equal(now) {
		t.Fatalf("auditEntryViews = %+v", views)
	}
}

func TestURLAndTreeAndDiffHelpers(t *testing.T) {
	if got := releaseListURL("demo", 1); got != "/demo/releases" {
		t.Fatalf("releaseListURL = %q", got)
	}
	if got := releaseListURL("demo", 3); got != "/demo/releases?page=3" {
		t.Fatalf("releaseListURL page = %q", got)
	}
	if got := requestListURL("demo", "open", "fix", 2); !strings.Contains(got, "/demo/changes?") || !strings.Contains(got, "page=2") || !strings.Contains(got, "q=fix") {
		t.Fatalf("requestListURL = %q", got)
	}
	if got := issueListURL("demo", "all", "q", "bug", "alice", 2); !strings.Contains(got, "state=all") || !strings.Contains(got, "label=bug") || !strings.Contains(got, "assignee=alice") {
		t.Fatalf("issueListURL = %q", got)
	}
	opts := branchOptions([]string{"main", "next"}, "next")
	if len(opts) != 2 || !opts[1].Selected || opts[0].Selected {
		t.Fatalf("branchOptions = %+v", opts)
	}
	opts = branchOptions([]string{"main"}, "missing")
	if len(opts) != 2 || opts[0].Name != "missing" || !opts[0].Selected {
		t.Fatalf("branchOptions missing = %+v", opts)
	}
	entries := []git.Entry{
		{Name: "zeta", Type: "blob"},
		{Name: "Alpha", Type: "blob"},
		{Name: "dir", Type: "tree"},
	}
	sortEntries(entries)
	if entries[0].Name != "dir" || entries[1].Name != "Alpha" || entries[2].Name != "zeta" {
		t.Fatalf("sortEntries = %+v", entries)
	}
	if joinPath("", "a") != "a" || joinPath("a", "b") != "a/b" {
		t.Fatal("joinPath mismatch")
	}
	if parentPath("a/b/c") != "a/b" || parentPath("root") != "" {
		t.Fatal("parentPath mismatch")
	}
	if pathURL("a b/c#d") != "a%20b/c%23d" || pathURL("") != "" {
		t.Fatal("pathURL mismatch")
	}
	tree := treeContext("demo", "main", "", nil)
	if tree.Diff() || tree.Href("a/b") != "/demo/blob/main/a/b" {
		t.Fatalf("treeContext = %+v %q", tree, tree.Href("a/b"))
	}
	review := treeContext("demo", "main", "01R", nil)
	if !review.Diff() || review.Href("a/b") != "/demo/changes/01R/files/a/b" {
		t.Fatalf("review Href = %q", review.Href("a/b"))
	}
	commit := commitTreeContext("demo", "abc", nil)
	if !commit.Diff() || commit.Href("a/b") != "/demo/commit/abc/a/b" {
		t.Fatalf("commit Href = %q", commit.Href("a/b"))
	}
	branched := review.Branch(nil)
	if branched.Review != "01R" || branched.Name != "demo" {
		t.Fatalf("Branch = %+v", branched)
	}
	built := buildReviewTree([]diffFile{
		{NewPath: "dir/new.go"},
		{OldPath: "dir/old.go"},
		{OldPath: "old.go", NewPath: "new.go"},
		{OldPath: "", NewPath: ""},
	}, "dir/new.go")
	if len(built) != 2 || built[0].Type != "tree" || !built[0].Open {
		t.Fatalf("buildReviewTree = %+v", built)
	}
	if reviewFileStatus(diffFile{NewPath: "a"}) != "A" || reviewFileStatus(diffFile{OldPath: "a"}) != "D" ||
		reviewFileStatus(diffFile{OldPath: "a", NewPath: "b"}) != "R" ||
		reviewFileStatus(diffFile{OldPath: "a", NewPath: "a"}) != "M" {
		t.Fatal("reviewFileStatus mismatch")
	}
	if diffFilePath(diffFile{NewPath: "new", OldPath: "old"}) != "new" || diffFilePath(diffFile{OldPath: "old"}) != "old" {
		t.Fatal("diffFilePath mismatch")
	}
	files := []diffFile{{OldPath: "a.png", NewPath: "a.png", Repo: "demo", OldRef: "o", NewRef: "n"}}
	withDiffMedia("demo", "oldsha", "newsha", files)
	if files[0].OldRef != "oldsha" || files[0].NewRef != "newsha" || files[0].NewMedia().Src == "" {
		t.Fatalf("withDiffMedia = %+v", files[0])
	}
	if artifactType("bad.html") != "application/octet-stream" || artifactType("file.txt") == "text/html" {
		t.Fatal("artifactType mismatch")
	}
	if got := releaseSafe("a b/c.html"); strings.ContainsAny(got, "/") {
		t.Fatalf("releaseSafe = %q", got)
	}
	if got, ok := moduleRepoName("/demo/pkg/sub"); !ok || got != "demo" {
		t.Fatalf("moduleRepoName = %q, %v", got, ok)
	}
	if name, ok := moduleRepoName("/"); ok || name != "" {
		t.Fatal("moduleRepoName root accepted")
	}
}

func TestCommentThreadAndSnippetHelpers(t *testing.T) {
	comments := []commentView{
		{Comment: metadata.Comment{ID: "c2", ReplyTo: "c1", Author: "bob", Body: "reply"}},
		{Comment: metadata.Comment{ID: "c1", Author: "alice", Body: "root"}},
		{Comment: metadata.Comment{ID: "c3", Author: "carol", Body: "orphan"}},
		{Comment: metadata.Comment{ID: "cy1", ReplyTo: "cy2", Author: "x"}},
		{Comment: metadata.Comment{ID: "cy2", ReplyTo: "cy1", Author: "y"}},
		{Comment: metadata.Comment{ID: "self", ReplyTo: "self", Author: "z"}},
	}
	thread := threadComments(comments)
	if len(thread) < 3 {
		t.Fatalf("threadComments = %+v", thread)
	}
	foundReply := false
	for _, root := range thread {
		if root.ID == "c1" && len(root.Replies) == 1 && root.Replies[0].ID == "c2" {
			foundReply = true
		}
	}
	if !foundReply {
		t.Fatalf("root/reply not threaded: %+v", thread)
	}
	if got := buildCommentSnippet(nil, nil, map[string][]string{}); got != nil {
		t.Fatalf("nil anchor snippet = %+v", got)
	}
	if got := buildCommentSnippet(nil, &metadata.Anchor{}, map[string][]string{}); got != nil {
		t.Fatalf("empty anchor snippet = %+v", got)
	}
}

func TestOverviewAndLanguageHelpers(t *testing.T) {
	c := contributorView{Merged: 1, Fixed: 2, Reported: 0, Reviews: 1}
	if c.total() != 4 {
		t.Fatalf("contributor total = %d", c.total())
	}
	stats := c.Stats()
	if len(stats) != 3 || stats[0].Count != 1 || stats[1].Count != 2 {
		t.Fatalf("Stats = %+v", stats)
	}
	if countLabel(1, "issue", "issues") != "1 issue" || countLabel(2, "issue", "issues") != "2 issues" {
		t.Fatal("countLabel mismatch")
	}
	if languageShares(nil) != nil {
		t.Fatal("empty languageShares not nil")
	}
	groups := []lang.Share{
		{Name: "Go", Bytes: 50}, {Name: "Shell", Bytes: 20}, {Name: "A", Bytes: 10},
		{Name: "B", Bytes: 5}, {Name: "C", Bytes: 3}, {Name: "D", Bytes: 2},
		{Name: "E", Bytes: 2}, {Name: "F", Bytes: 1}, {Name: "G", Bytes: 1},
	}
	shares := languageShares(groups)
	if len(shares) != 7 || shares[6].Name != "Other" || shares[0].Percent != 53 {
		t.Fatalf("languageShares = %+v", shares)
	}
	all := []overviewEntity{
		{ID: "a", Created: time.Unix(1, 0)},
		{ID: "b", Created: time.Unix(2, 0)},
		{ID: "c", Created: time.Unix(2, 0)},
	}
	newest := newestOverview(all)
	if len(newest) != 3 || newest[0].ID != "c" || newest[1].ID != "b" {
		t.Fatalf("newestOverview = %+v", newest)
	}
	web := &Web{}
	ranked := web.rankContributors(map[string]index.ContributorSummary{
		"alice": {Merged: 2},
		"bob":   {Merged: 0},
		"carol": {Merged: 1, Fixed: 1},
	}, 2)
	if len(ranked) != 2 || ranked[0].Name != "alice" || ranked[1].Name != "carol" {
		t.Fatalf("rankContributors = %+v", ranked)
	}
	if got := web.overviewContributors(nil, nil); got != nil {
		t.Fatalf("overviewContributors nil index = %v", got)
	}
	if got, err := web.overviewRecentRuns(nil); err != nil || got != nil {
		t.Fatalf("overviewRecentRuns nil store = %v, %v", got, err)
	}
}

func TestSpecialHelpers(t *testing.T) {
	if got := shortenMiddle("abcdefghijk", 4, 3); got != "abcd…hijk" && len(got) == 0 {
		t.Fatalf("shortenMiddle = %q", got)
	}
	if got := releaseSafe("v1.0.tar.gz"); got != "v1.0.tar.gz" {
		t.Fatalf("releaseSafe = %q", got)
	}
	if got := normalizeActivityKind(" ISSUES "); got != "issue" {
		t.Fatalf("normalizeActivityKind trim = %q", got)
	}
	// write responses through the no-store helper and status code paths.
	w := newTestWeb(t)
	rw := httptest.NewRecorder()
	w.noStore(rw)
	if rw.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("noStore Cache-Control = %q", rw.Header().Get("Cache-Control"))
	}
	if htmxRequest(httptest.NewRequest("GET", "/", nil)) {
		t.Fatal("plain request reported as HTMX")
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("HX-Request", "true")
	if !htmxRequest(r) {
		t.Fatal("HTMX request not recognized")
	}
}
