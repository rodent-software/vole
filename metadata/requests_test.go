package metadata

// A review thread lives in the same tree as the request it discusses, so the
// parser is also the boundary that decides what a comment file may look like.
// These tests hold the two halves: a comment is accepted exactly when it has an
// author and a timestamp, and anything else in the subtree is refused with the
// path named.

import (
	"errors"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
)

const (
	reqIDA = "01M5JR2JK29KKMAA1T9MDNTRB1" // the request
	reqIDB = "01M5JR2JK29KKMAA1T9MDNTRB2" // a comment
	reqIDC = "01M5JR2JK29KKMAA1T9MDNTRB3" // the author's account, and what the writer last saw
	reqIDD = "01M5JR2JK29KKMAA1T9MDNTRB4" // an approver who is not the author
)

func requestBody(head string) string {
	return "---\n" +
		`title: "Land the retry"` + "\n" +
		"state: open\n" +
		"author: keenan\n" +
		"base: main\n" +
		"head: " + head + "\n" +
		"created: 2026-10-22T22:00:00Z\n" +
		"---\n" +
		"why this change\n"
}

const (
	headSHA = "0123456789abcdef0123456789abcdef01234567"
	sideSHA = "89abcdef0123456789abcdef0123456789abcdef"
)

func TestParseReadsTheDiscussion(t *testing.T) {
	t.Parallel()
	list, err := ParseRequests(map[string]string{
		ChangesDir + "/" + reqIDA + "/change.md":                              requestBody(headSHA),
		ChangesDir + "/" + reqIDA + "/comments/" + reqIDB + ".md":             "---\nauthor: wilbur\ncreated: 2026-10-22T23:00:00Z\n---\nOne question.\n",
		ChangesDir + "/" + reqIDA + "/approvals/wilbur.md":                    "---\nbase: main\nhead: " + headSHA + "\ncreated: 2026-10-22T23:10:00Z\n---\n",
		ChangesDir + "/" + reqIDA + "/comments/01M5JR2JK29KKMAA1T9MDNTRBZ.md": "---\nauthor: keenan\ncreated: 2026-10-22T23:05:00Z\n---\nEarlier.\n",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("requests = %d, want 1", len(list))
	}
	req := list[0]
	if len(req.Comments) != 2 {
		t.Fatalf("comments = %d, want 2", len(req.Comments))
	}
	// Sorted by id, which is time-ordered, so a thread reads in the order it was
	// written rather than in whatever order the tree was walked.
	if req.Comments[0].Author != "wilbur" || req.Comments[1].Author != "keenan" {
		t.Fatalf("comment order: %s then %s", req.Comments[0].Author, req.Comments[1].Author)
	}
	if strings.TrimSpace(req.Comments[0].Body) != "One question." {
		t.Fatalf("body = %q", req.Comments[0].Body)
	}
	if len(req.Approvals) != 1 || req.Approvals[0].Principal != "wilbur" {
		t.Fatalf("approvals = %+v", req.Approvals)
	}
}

func TestParseRequestsSortsCommentsByCreationTime(t *testing.T) {
	t.Parallel()
	const (
		earlyID = "01M5JR2JK29KKMAA1T9MDNTRCZ"
		tieAID  = "01M5JR2JK29KKMAA1T9MDNTRCA"
		tieCID  = "01M5JR2JK29KKMAA1T9MDNTRCC"
	)
	list, err := ParseRequests(map[string]string{
		ChangesDir + "/" + reqIDA + "/change.md": requestBody(headSHA),
		// The earliest comment has the largest id; the two at 23:03 tie on time.
		ChangesDir + "/" + reqIDA + "/comments/" + earlyID + ".md": "---\nauthor: early\ncreated: 2026-10-22T23:01:00Z\n---\nEarliest.\n",
		ChangesDir + "/" + reqIDA + "/comments/" + tieAID + ".md":  "---\nauthor: tie-a\ncreated: 2026-10-22T23:03:00Z\n---\nSame instant, first id.\n",
		ChangesDir + "/" + reqIDA + "/comments/" + tieCID + ".md":  "---\nauthor: tie-c\ncreated: 2026-10-22T23:03:00Z\n---\nSame instant, second id.\n",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []string
	for _, comment := range list[0].Comments {
		got = append(got, comment.Author)
	}
	want := []string{"early", "tie-a", "tie-c"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("comment order = %v, want %v", got, want)
	}
}

func TestCommentNeedsAnAuthorAndATime(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, body, want string }{
		{"no author", "---\ncreated: 2026-10-22T23:00:00Z\n---\ntext\n", "author is required"},
		{"no created", "---\nauthor: wilbur\n---\ntext\n", "created is required"},
		{"bad created", "---\nauthor: wilbur\ncreated: yesterday\n---\ntext\n", "created is required and must be RFC3339"},
		{"no frontmatter", "just text\n", "a comment is frontmatter with author and created"},
	}
	for _, c := range cases {
		_, err := ParseRequests(map[string]string{
			ChangesDir + "/" + reqIDA + "/change.md":                  requestBody(headSHA),
			ChangesDir + "/" + reqIDA + "/comments/" + reqIDB + ".md": c.body,
		})
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("%s: accepted: %v", c.name, err)
		}
		joined := strings.Join(ve.Problems, "; ")
		if !strings.Contains(joined, "comments/"+reqIDB+".md") || !strings.Contains(joined, c.want) {
			t.Fatalf("%s: unhelpful refusal: %v", c.name, ve.Problems)
		}
	}
}

// TestUnknownFileInARequestIsRefused: the subtree is a closed format, so a review
// note saved under the wrong name is a rejection with both shapes named, not a
// file the web silently ignores.
func TestUnknownFileInARequestIsRefused(t *testing.T) {
	t.Parallel()
	_, err := ParseRequests(map[string]string{
		ChangesDir + "/" + reqIDA + "/change.md": requestBody(headSHA),
		ChangesDir + "/" + reqIDA + "/review.md": "---\nauthor: wilbur\ncreated: 2026-10-22T23:00:00Z\n---\nnote\n",
	})
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("accepted: %v", err)
	}
	joined := strings.Join(ve.Problems, "; ")
	for _, want := range []string{"review.md", "change.md", "approvals/", "comments/"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("refusal does not mention %q: %v", want, ve.Problems)
		}
	}
}

func TestCommentPaths(t *testing.T) {
	t.Parallel()
	path := RequestCommentPath(reqIDA, reqIDB)
	if path != "changes/"+reqIDA+"/comments/"+reqIDB+".md" {
		t.Fatalf("path = %q", path)
	}
	if !IsRequestCommentPath(path) {
		t.Fatal("a comment path was not recognised")
	}
	for _, other := range []string{
		"changes/" + reqIDA + "/change.md",
		"changes/" + reqIDA + "/approvals/" + reqIDB + ".md",
		"issues/" + reqIDA + "/comments/" + reqIDB + ".md",
	} {
		if IsRequestCommentPath(other) {
			t.Fatalf("%q was mistaken for a request comment", other)
		}
	}
}

func TestRepliesAllowAnyCommentAsParent(t *testing.T) {
	t.Parallel()
	const (
		rootID   = "01M5JR2JK29KKMAA1T9MDNTRC1"
		replyID  = "01M5JR2JK29KKMAA1T9MDNTRC2"
		deeperID = "01M5JR2JK29KKMAA1T9MDNTRC3"
	)
	requestPath := ChangesDir + "/" + reqIDA + "/change.md"
	commentPath := func(id string) string {
		return ChangesDir + "/" + reqIDA + "/comments/" + id + ".md"
	}
	root := "---\nauthor: wilbur\ncreated: 2026-10-22T23:00:00Z\n---\nRoot.\n"
	reply := "---\nauthor: keenan\ncreated: 2026-10-22T23:01:00Z\nreply_to: " + rootID + "\n---\nReply.\n"
	deeper := "---\nauthor: wilbur\ncreated: 2026-10-22T23:02:00Z\nreply_to: " + replyID + "\n---\nDeeper.\n"

	list, err := ParseRequests(map[string]string{
		requestPath:           requestBody(headSHA),
		commentPath(rootID):   root,
		commentPath(replyID):  reply,
		commentPath(deeperID): deeper,
	})
	if err != nil {
		t.Fatalf("nested replies: %v", err)
	}
	comments := list[0].Comments
	if len(comments) != 3 || comments[1].ReplyTo != rootID || comments[2].ReplyTo != replyID {
		t.Fatalf("replies were not read: %+v", comments)
	}

	raw, err := RenderComment(&Comment{
		ID: replyID, Author: "keenan", Created: time.Date(2026, 10, 22, 23, 1, 0, 0, time.UTC),
		Body: "Reply.\n", ReplyTo: rootID,
	})
	if err != nil || !strings.Contains(string(raw), "reply_to: "+rootID) {
		t.Fatalf("render reply: %v\n%s", err, raw)
	}

	// A missing parent is not a parse error: the UI synthesizes a tombstone for
	// it, which also keeps older metadata readable.
	_, err = ParseRequests(map[string]string{
		requestPath:          requestBody(headSHA),
		commentPath(replyID): "---\nauthor: keenan\ncreated: 2026-10-22T23:01:00Z\nreply_to: 01M5JR2JK29KKMAA1T9MDNTRZZ\n---\nOrphan.\n",
	})
	if err != nil {
		t.Fatalf("orphan reply was rejected: %v", err)
	}
}

// A merged request is a record of a landing, so the file has to name the commit
// that landed. Without this, "merged" would be a claim no commit backs, and a
// reopened request could keep a stale one.
func TestMergedStateNamesTheCommitThatLanded(t *testing.T) {
	t.Parallel()
	base := map[string]string{
		ChangesDir + "/" + reqIDA + "/change.md": "",
	}
	merged := func(extra string) map[string]string {
		m := map[string]string{}
		for k := range base {
			m[k] = "---\n" +
				`title: "Land the retry"` + "\n" +
				"state: merged\n" +
				"author: keenan\n" +
				"base: main\n" +
				"head: " + headSHA + "\n" +
				"created: 2026-10-22T22:00:00Z\n" +
				extra +
				"---\n" +
				"why this change\n"
		}
		return m
	}

	verified := "merged_head: " + sideSHA + "\nmerged_by: wilbur\nmerged_at: 2026-10-23T09:00:00Z\n"
	if _, err := ParseRequests(merged(verified)); err != nil {
		t.Fatalf("a merged request with a commit was refused: %v", err)
	}
	// merged_base records what the base pointed at before the landing, which is what
	// a merged request is diffed against. It is optional on read so records written
	// before it existed still load, but the value has to be a commit.
	withBase := merged(verified + "merged_base: " + headSHA + "\n")
	list, err := ParseRequests(withBase)
	if err != nil {
		t.Fatalf("a merged request naming its base was refused: %v", err)
	}
	if list[0].MergedBase != headSHA {
		t.Fatalf("merged_base = %q, want %q", list[0].MergedBase, headSHA)
	}
	for name, extra := range map[string]string{
		"no merged_head":      "merged_by: wilbur\nmerged_at: 2026-10-23T09:00:00Z\n",
		"short merged_head":   "merged_head: " + headSHA[:12] + "\nmerged_by: wilbur\nmerged_at: 2026-10-23T09:00:00Z\n",
		"short merged_base":   verified + "merged_base: " + headSHA[:12] + "\n",
		"no merged_by":        "merged_head: " + sideSHA + "\nmerged_at: 2026-10-23T09:00:00Z\n",
		"no merged_at":        "merged_head: " + sideSHA + "\nmerged_by: wilbur\n",
		"merged_at is not TS": "merged_head: " + sideSHA + "\nmerged_by: wilbur\nmerged_at: yesterday\n",
	} {
		if _, err := ParseRequests(merged(extra)); err == nil {
			t.Errorf("a merged request with %s was accepted", name)
		}
	}
	// A request that is not merged may not carry the record either.
	for field, line := range map[string]string{
		"merged_head": "merged_head: " + sideSHA + "\n",
		"merged_base": "merged_base: " + sideSHA + "\n",
	} {
		pending := map[string]string{
			ChangesDir + "/" + reqIDA + "/change.md": "---\n" +
				`title: "Land the retry"` + "\n" +
				"state: open\n" +
				"author: keenan\n" +
				"base: main\n" +
				"head: " + headSHA + "\n" +
				"created: 2026-10-22T22:00:00Z\n" +
				line +
				"---\n",
		}
		if _, err := ParseRequests(pending); err == nil {
			t.Errorf("an open request with a %s was accepted", field)
		}
	}
}

// A request may record the branch its head came from. It is provenance, not
// authorisation: the commit is what the gate matches, so a branch that has moved on
// must not carry the request's approval to the new tip. The field is optional so
// records written before it existed still load, and it must be a branch name with a
// commit behind it.
func TestHeadRefIsAHeadingNotAnApproval(t *testing.T) {
	t.Parallel()
	body := func(extra string) map[string]string {
		return map[string]string{
			ChangesDir + "/" + reqIDA + "/change.md": "---\n" +
				`title: "Land the retry"` + "\n" +
				"state: open\n" +
				"author: keenan\n" +
				"base: main\n" +
				"head: " + headSHA + "\n" +
				extra +
				"created: 2026-10-22T22:00:00Z\n" +
				"---\n",
		}
	}
	list, err := ParseRequests(body("head_ref: contrib/keenan/fix\n"))
	if err != nil {
		t.Fatalf("a request naming its branch was refused: %v", err)
	}
	if list[0].HeadRef != "contrib/keenan/fix" {
		t.Fatalf("head_ref = %q, want contrib/keenan/fix", list[0].HeadRef)
	}
	for name, extra := range map[string]string{
		"a full ref": "head_ref: refs/heads/main\n",
		"a space":    "head_ref: two words\n",
	} {
		if _, err := ParseRequests(body(extra)); err == nil {
			t.Errorf("head_ref with %s was accepted", name)
		}
	}
	noHead := map[string]string{
		ChangesDir + "/" + reqIDA + "/change.md": "---\n" +
			`title: "Land the retry"` + "\n" +
			"state: open\n" +
			"author: keenan\n" +
			"base: main\n" +
			"head_ref: main\n" +
			"created: 2026-10-22T22:00:00Z\n" +
			"---\n",
	}
	if _, err := ParseRequests(noHead); err == nil {
		t.Error("a branch with no head commit was accepted")
	}

	// The writer round-trips the field, and refuses what the reader would refuse.
	now := time.Date(2026, 10, 22, 22, 0, 0, 0, time.UTC)
	req, err := NewRequest("Land it", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "contrib/keenan/fix"
	raw, err := renderRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParseRequests(map[string]string{ChangesDir + "/" + req.ID + "/change.md": string(raw)})
	if err != nil {
		t.Fatalf("the writer produced a request the reader refuses: %v", err)
	}
	if again[0].HeadRef != req.HeadRef {
		t.Fatalf("round trip head_ref = %q, want %q", again[0].HeadRef, req.HeadRef)
	}
	bad, err := NewRequest("Land it", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	bad.HeadRef = "refs/heads/main"
	if err := validateRequestForWrite(bad); err == nil {
		t.Error("the writer accepted a head_ref that is not a branch name")
	}

	// The gate matches the commit. A branch name on the request authorises nothing.
	reqs := []*Request{{
		ID: reqIDA, Title: "Land it", Author: "keenan", Base: "main",
		Head: headSHA, HeadRef: "contrib/keenan/fix", State: "open",
		Approvals: []Approval{{Principal: "wilbur", Base: "main", Head: headSHA}},
	}}
	m, err := FindApprovedMatch(nil, reqs, ApprovalRequirement{Branch: "main", NewTip: headSHA, Required: 1})
	if err != nil || m == nil {
		t.Fatalf("the approved head did not match: %v, %v", m, err)
	}
	m, err = FindApprovedMatch(nil, reqs, ApprovalRequirement{Branch: "main", NewTip: sideSHA, Required: 1})
	if err != nil || m != nil {
		t.Fatalf("a branch name authorised %s: %v, %v", sideSHA, m, err)
	}
}

// "merged" is not settable through the generic state writer: it has to travel with
// the commit, so MarkMerged is the only way in.
func TestMergedIsNotAGenericState(t *testing.T) {
	t.Parallel()
	var g *git.Repo
	if _, err := SetRequestState(g, reqIDA, "merged", "keenan"); err == nil {
		t.Fatal("SetRequestState accepted merged")
	}
}

// A request may name the issues it closes. The file is the record, so the ids have to
// be full ones — a prefix that collides is exactly the mistake this format refuses.
func TestClosesIsAFullIdList(t *testing.T) {
	t.Parallel()
	body := func(closes string) map[string]string {
		return map[string]string{
			ChangesDir + "/" + reqIDA + "/change.md": "---\n" +
				`title: "Land the retry"` + "\n" +
				"state: open\n" +
				"author: keenan\n" +
				"base: main\n" +
				"head: " + headSHA + "\n" +
				closes +
				"created: 2026-10-22T22:00:00Z\n" +
				"---\n",
		}
	}
	const issueA = "01M5JR2JK29KKMAA1T9MDNTRB5"
	const issueB = "01M5JR2JK29KKMAA1T9MDNTRB6"

	list, err := ParseRequests(body("closes:\n  - " + issueB + "\n  - " + issueA + "\n  - " + issueA + "\n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Sorted and deduplicated, so two writers that link the same issues render the
	// same file.
	if got := strings.Join(list[0].Closes, ","); got != issueA+","+issueB {
		t.Fatalf("closes = %s, want %s,%s", got, issueA, issueB)
	}
	for _, bad := range []string{"  - 01M5JR2\n", "  - not-an-id\n"} {
		if _, err := ParseRequests(body("closes:\n" + bad)); err == nil {
			t.Fatalf("closes entry %q was accepted", strings.TrimSpace(bad))
		}
	}
}

// The mark and the closures are one commit: a merge that cannot write both writes
// neither, and an issue somebody else already closed is left alone.
func TestMarkMergedClosesLinkedIssues(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := git.InitBare(root, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(root)
	tree, err := g.MkTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := g.CommitTree(tree, "", "seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(Ref, seed); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	linked, err := NewIssue("Linked", "", "keenan", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateIssue(g, linked, "keenan"); err != nil {
		t.Fatal(err)
	}
	shut, err := NewIssue("Already closed", "", "keenan", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateIssue(g, shut, "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetIssueState(g, shut.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	req, err := NewRequest("Land it", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	req.Closes = []string{linked.ID, shut.ID}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	// A link to an issue that does not exist is refused when the request is written.
	typo, err := NewRequest("Typo", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	typo.Closes = []string{"01M5JR2JK29KKMAA1T9MDNTRBZ"}
	if err := CreateRequest(g, typo, "keenan"); err == nil {
		t.Fatal("a request closing a non-existent issue was written")
	}

	got, closed, err := MarkMerged(g, req.ID, sideSHA, headSHA, headSHA, "reviewer", now)
	if err != nil {
		t.Fatalf("mark: %v", err)
	}
	if got.State != "merged" || got.MergedHead != headSHA || got.MergedBase != sideSHA {
		t.Fatalf("request = %q/%q/%q", got.State, got.MergedBase, got.MergedHead)
	}
	if len(closed) != 1 || closed[0] != linked.ID {
		t.Fatalf("closed = %v, want [%s] — the already-closed issue is not rewritten", closed, linked.ID)
	}
	issues, err := LoadIssues(g, Ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, iss := range issues {
		if iss.ID == linked.ID && iss.State != "closed" {
			t.Fatalf("linked issue = %q, want closed", iss.State)
		}
	}
	// Marking again is a no-op, so a retried landing does not re-close anything.
	// A retry that cannot name the base keeps the one the record already has.
	if _, again, err := MarkMerged(g, req.ID, "", headSHA, headSHA, "reviewer", now); err != nil || len(again) != 0 {
		t.Fatalf("second mark = %v, %v", again, err)
	}
	if again, err := GetRequest(g, req.ID); err != nil {
		t.Fatal(err)
	} else if again.MergedBase != sideSHA {
		t.Fatalf("a retry without a base dropped it: merged_base = %q, want %q", again.MergedBase, sideSHA)
	}
}

// A request's head is what the review and the approvals name, so it may only move
// while the request is open: a merged request's head is the record of what landed,
// and a closed one is not going to land at all. The refusal lives in the writer so
// the CLI and the browser cannot disagree about it.
func TestSetRequestHeadMovesOnlyAnOpenRequest(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := git.InitBare(root, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(root)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	seed, err := g.CommitTree(mustTree(t, g), "", "seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(Ref, seed); err != nil {
		t.Fatal(err)
	}
	req, err := NewRequest("Land it", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}

	got, err := SetRequestHead(g, req.ID, sideSHA, "feature", "keenan")
	if err != nil || got.Head != sideSHA || got.HeadRef != "feature" {
		t.Fatalf("open head move = %s on %q, %v; want %s on feature", got.Head, got.HeadRef, err, sideSHA)
	}

	// Closed: the head is history, not a setting.
	if _, err := SetRequestState(g, req.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetRequestHead(g, req.ID, headSHA, "", "keenan"); err == nil {
		t.Fatal("a closed request's head moved")
	}

	// Merged: the head names what landed, so it is settled.
	if _, err := SetRequestState(g, req.ID, "open", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := MarkMerged(g, req.ID, "", sideSHA, sideSHA, "reviewer", now); err != nil {
		t.Fatal(err)
	}
	if _, err := SetRequestHead(g, req.ID, headSHA, "", "keenan"); err == nil {
		t.Fatal("a merged request's head moved")
	}
}

// Retargeting a stacked request changes the base and therefore the diff, so every
// approval that named the old base stops counting. A base may contain a slash, which
// is what a stacked request on another feature branch usually needs.
func TestSetRequestBaseRetargetsAStackedRequest(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	r, err := NewRequest("Stacked", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, r, "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveRequest(g, r.ID, "wilbur", "main", headSHA, now, "wilbur"); err != nil {
		t.Fatal(err)
	}

	got, err := SetRequestBase(g, r.ID, "feature/parent", "keenan")
	if err != nil || got.Base != "feature/parent" {
		t.Fatalf("retarget = %q, %v; want feature/parent", got.Base, err)
	}
	if got.CurrentApprovals() != 0 {
		t.Fatalf("an approval of the old base still counts: %+v", got.Approvals)
	}
	if len(got.Approvals) != 1 || got.Approvals[0].Base != "main" {
		t.Fatalf("the approval was not left as history: %+v", got.Approvals)
	}

	// Repeating the same base is not an edit, so the metadata branch does not move.
	before, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SetRequestBase(g, r.ID, "feature/parent", "keenan"); err != nil {
		t.Fatal(err)
	}
	after, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("a no-op retarget moved %s: %s -> %s", Ref, before, after)
	}

	// Closed and merged requests have settled their base.
	if _, err := SetRequestState(g, r.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetRequestBase(g, r.ID, "main", "keenan"); err == nil {
		t.Fatal("a closed request's base moved")
	}
	if _, err := SetRequestState(g, r.ID, "open", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := MarkMerged(g, r.ID, "", headSHA, headSHA, "reviewer", now); err != nil {
		t.Fatal(err)
	}
	if _, err := SetRequestBase(g, r.ID, "main", "keenan"); err == nil {
		t.Fatal("a merged request's base moved")
	}
}

// The request page posts base and head together, so the writer moves both in one
// metadata commit. Either field changing makes approvals stale; setting both to what
// they already are is not a commit.
func TestSetRequestTargetMovesBaseAndFollowedHead(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	r, err := NewRequest("Stacked", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	r.HeadRef = "feature"
	if err := CreateRequest(g, r, "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveRequest(g, r.ID, "wilbur", "main", headSHA, now, "wilbur"); err != nil {
		t.Fatal(err)
	}

	got, err := SetRequestTarget(g, r.ID, "next", sideSHA, "other", "keenan")
	if err != nil {
		t.Fatal(err)
	}
	if got.Base != "next" || got.Head != sideSHA || got.HeadRef != "other" {
		t.Fatalf("target = %s <- %s at %s", got.Base, got.Head, got.HeadRef)
	}
	if got.CurrentApprovals() != 0 {
		t.Fatalf("an approval of the old target still counts: %+v", got.Approvals)
	}

	// Repeating the same target is not an edit, so the metadata branch does not move.
	before, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SetRequestTarget(g, r.ID, "next", sideSHA, "other", "keenan"); err != nil {
		t.Fatal(err)
	}
	after, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("a no-op target move changed %s: %s -> %s", Ref, before, after)
	}

	if _, err := SetRequestState(g, r.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetRequestTarget(g, r.ID, "main", headSHA, "feature", "keenan"); err == nil {
		t.Fatal("a closed request's target moved")
	}
}

// A request opened from a branch follows it: a push moves the head to the new tip,
// the approval of the old tip stops counting, and a pinned or closed request is left
// alone. A sync that changes nothing does not grow the metadata log.
func TestSyncBranchHeadFollowsOpenRequests(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)

	mk := func(title, headRef, head string) *Request {
		r, err := NewRequest(title, "", "keenan", "main", head, now)
		if err != nil {
			t.Fatal(err)
		}
		r.HeadRef = headRef
		if err := CreateRequest(g, r, "keenan"); err != nil {
			t.Fatal(err)
		}
		return r
	}
	followed := mk("Followed", "feature", headSHA)
	pinned := mk("Pinned", "", headSHA)
	closed := mk("Closed", "feature", headSHA)
	if _, err := SetRequestState(g, closed.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveRequest(g, followed.ID, "wilbur", "main", headSHA, now, "wilbur"); err != nil {
		t.Fatal(err)
	}

	n, err := SyncBranchHead(g, "feature", sideSHA, "keenan")
	if err != nil || n != 1 {
		t.Fatalf("sync = %d, %v; want 1", n, err)
	}
	got, err := GetRequest(g, followed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Head != sideSHA || got.HeadRef != "feature" {
		t.Fatalf("followed = %s on %q, want %s on feature", got.Head, got.HeadRef, sideSHA)
	}
	if got.CurrentApprovals() != 0 {
		t.Fatalf("the approval of the old head still counts: %+v", got.Approvals)
	}
	if len(got.Approvals) != 1 || got.Approvals[0].Head != headSHA {
		t.Fatalf("the approval was not left as history: %+v", got.Approvals)
	}
	for _, want := range []*Request{pinned, closed} {
		cur, err := GetRequest(g, want.ID)
		if err != nil {
			t.Fatal(err)
		}
		if cur.Head != headSHA {
			t.Fatalf("%s moved to %s", cur.Title, cur.Head)
		}
	}

	// A ref that already names the head is not a change, so it must not add a commit.
	before, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := SyncBranchHead(g, "feature", sideSHA, "keenan"); err != nil || n != 0 {
		t.Fatalf("second sync = %d, %v", n, err)
	}
	after, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("a no-op sync moved %s: %s -> %s", Ref, before, after)
	}
	if n, err := SyncBranchHead(g, "other", sideSHA, "keenan"); err != nil || n != 0 {
		t.Fatalf("unrelated branch sync = %d, %v", n, err)
	}
}

// The head can move between reading a request and approving it, because a push to
// the followed branch moves it, and the base can move when a stacked request is
// retargeted. The approval must name the target the approver saw, so the writer
// refuses a moved base or head instead of approving the new one.
func TestApproveRequestRefusesAMovedTarget(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	r, err := NewRequest("Land it", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	r.HeadRef = "feature"
	if err := CreateRequest(g, r, "keenan"); err != nil {
		t.Fatal(err)
	}

	if _, err := ApproveRequest(g, r.ID, "wilbur", "main", sideSHA, now, "wilbur"); err == nil ||
		!strings.Contains(err.Error(), "moved from") ||
		!strings.Contains(err.Error(), "review the new head") {
		t.Fatalf("a moved head was approved: %v", err)
	}
	got, err := GetRequest(g, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Approvals) != 0 {
		t.Fatalf("a refused approval was written: %+v", got.Approvals)
	}

	// Retargeting is the other way the review target can move under an approver.
	if _, err := SetRequestBase(g, r.ID, "next", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveRequest(g, r.ID, "wilbur", "main", headSHA, now, "wilbur"); err == nil ||
		!strings.Contains(err.Error(), "moved base from main to next") {
		t.Fatalf("a moved base was approved: %v", err)
	}
	if _, err := SetRequestBase(g, r.ID, "main", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveRequest(g, r.ID, "wilbur", "main", headSHA, now, "wilbur"); err != nil {
		t.Fatal(err)
	}
	got, err = GetRequest(g, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Approvals) != 1 || got.Approvals[0].Head != headSHA {
		t.Fatalf("approval = %+v, want head %s", got.Approvals, headSHA)
	}
}

// Withdrawing an approval removes only that account's file. It is idempotent and
// leaves other reviewers untouched; closed requests cannot be changed this way.
func TestUnapproveRequestWithdrawsOnlyThatAccount(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	r, err := NewRequest("Withdraw", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, r, "keenan"); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"wilbur", "albert"} {
		if _, err := ApproveRequest(g, r.ID, who, "main", headSHA, now, who); err != nil {
			t.Fatal(err)
		}
	}
	got, err := UnapproveRequest(g, r.ID, "wilbur", "main", headSHA, "wilbur")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Approvals) != 1 || got.Approvals[0].Principal != "albert" {
		t.Fatalf("approvals after withdrawal = %+v", got.Approvals)
	}
	cur, err := GetRequest(g, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(cur.Approvals) != 1 || cur.Approvals[0].Principal != "albert" {
		t.Fatalf("stored approvals after withdrawal = %+v", cur.Approvals)
	}
	// A second withdrawal changes nothing and does not add a commit.
	before, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UnapproveRequest(g, r.ID, "wilbur", "main", headSHA, "wilbur"); err != nil {
		t.Fatal(err)
	}
	after, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("no-op withdrawal moved %s: %s -> %s", Ref, before, after)
	}
	if _, err := SetRequestState(g, r.ID, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := UnapproveRequest(g, r.ID, "albert", "main", headSHA, "albert"); err == nil {
		t.Fatal("a closed request's approval was withdrawn")
	}
}

// Like ApproveRequest, withdrawing an approval checks the expected target inside
// the write, so a retarget or moved head cannot remove an approval of a target the
// reader did not see.
func TestUnapproveRequestRefusesAMovedTarget(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	r, err := NewRequest("Land it", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	r.HeadRef = "feature"
	if err := CreateRequest(g, r, "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveRequest(g, r.ID, "wilbur", "main", headSHA, now, "wilbur"); err != nil {
		t.Fatal(err)
	}
	if _, err := UnapproveRequest(g, r.ID, "wilbur", "main", sideSHA, "wilbur"); err == nil ||
		!strings.Contains(err.Error(), "moved from") ||
		!strings.Contains(err.Error(), "review the new head") {
		t.Fatalf("a moved head withdrew the approval: %v", err)
	}
	if _, err := SetRequestBase(g, r.ID, "next", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := UnapproveRequest(g, r.ID, "wilbur", "main", headSHA, "wilbur"); err == nil ||
		!strings.Contains(err.Error(), "moved base from main to next") {
		t.Fatalf("a moved base withdrew the approval: %v", err)
	}
	got, err := GetRequest(g, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Approvals) != 1 || got.Approvals[0].Principal != "wilbur" {
		t.Fatalf("a stale withdrawal removed the approval: %+v", got.Approvals)
	}
}

// A merged record names what landed. If the followed branch moves after the landing
// was prepared, head is frozen to the reviewed commit rather than following the
// branch past it.
func TestMarkMergedFreezesTheReviewedHead(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	r, err := NewRequest("Land it", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	r.HeadRef = "feature"
	if err := CreateRequest(g, r, "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncBranchHead(g, "feature", sideSHA, "keenan"); err != nil {
		t.Fatal(err)
	}
	got, _, err := MarkMerged(g, r.ID, "", headSHA, headSHA, "reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Head != headSHA || got.MergedHead != headSHA {
		t.Fatalf("merged record = head %s, merged %s; want both %s", got.Head, got.MergedHead, headSHA)
	}
}

func newRequestRepo(t *testing.T) *git.Repo {
	t.Helper()
	root := t.TempDir()
	if err := git.InitBare(root, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(root)
	seed, err := g.CommitTree(mustTree(t, g), "", "seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(Ref, seed); err != nil {
		t.Fatal(err)
	}
	return g
}

// A link is often discovered after a request is opened, so it can be set later. The
// same rules apply: a full id, an issue that exists, and only while the request can
// still land.
func TestSetRequestClosesEditsAnOpenRequest(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := git.InitBare(root, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(root)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	seed, err := g.CommitTree(mustTree(t, g), "", "seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(Ref, seed); err != nil {
		t.Fatal(err)
	}
	iss, err := NewIssue("Later", "", "keenan", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateIssue(g, iss, "keenan"); err != nil {
		t.Fatal(err)
	}
	req, err := NewRequest("Land it", "", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}

	got, err := SetRequestCloses(g, req.ID, []string{iss.ID}, "keenan")
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if len(got.Closes) != 1 || got.Closes[0] != iss.ID {
		t.Fatalf("closes = %v, want [%s]", got.Closes, iss.ID)
	}
	// A second call with the same set is not an edit, so the branch does not move.
	if _, err := SetRequestCloses(g, req.ID, []string{iss.ID}, "keenan"); err != nil {
		t.Fatalf("re-link: %v", err)
	}
	for _, bad := range [][]string{{"01M5JR2JK29KKMAA1T9MDNTRBZ"}, {"short"}} {
		if _, err := SetRequestCloses(g, req.ID, bad, "keenan"); err == nil {
			t.Fatalf("closes %v was accepted", bad)
		}
	}
	// Once merged, the list is a record of what happened, not a setting.
	if _, _, err := MarkMerged(g, req.ID, sideSHA, headSHA, headSHA, "reviewer", now); err != nil {
		t.Fatal(err)
	}
	if _, err := SetRequestCloses(g, req.ID, nil, "keenan"); err == nil {
		t.Fatal("a merged request's links were changed")
	}
}

// The prose is not what a review names, so correcting it does not start the
// review over and is not limited to an open request. The writer still validates the
// record it is about to store.
func TestSetRequestDetailsEditsTitleAndBody(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("First draft", "why\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}

	got, err := SetRequestDetails(g, req.ID, "  Better title  ", "clearer why\n", "keenan")
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if got.Title != "Better title" || got.Description != "clearer why\n" {
		t.Fatalf("edited request = %q / %q", got.Title, got.Description)
	}
	stored, err := GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Title != "Better title" || strings.TrimSpace(stored.Description) != "clearer why" {
		t.Fatalf("stored request = %q / %q", stored.Title, stored.Description)
	}

	// An edit that changes nothing is not a commit.
	tip, err := g.RevParse(Ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SetRequestDetails(g, req.ID, "Better title", "clearer why\n", "keenan"); err != nil {
		t.Fatalf("repeat edit: %v", err)
	}
	if next, _ := g.RevParse(Ref); next != tip {
		t.Fatal("an edit that changed nothing moved the branch")
	}

	if _, err := SetRequestDetails(g, req.ID, " ", "clearer why\n", "keenan"); err == nil {
		t.Fatal("a blank title was accepted")
	}
}

func mustTree(t *testing.T, g *git.Repo) string {
	t.Helper()
	tree, err := g.MkTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}
