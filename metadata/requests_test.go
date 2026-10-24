package metadata

// A review thread lives in the same tree as the request it discusses, so the
// parser is also the boundary that decides what a comment file may look like.
// These tests hold the two halves: a comment is accepted exactly when it has an
// author and a timestamp, and anything else in the subtree is refused with the
// path named.

import (
	"strings"
	"testing"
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
		"author_id: " + reqIDC + "\n" +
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
		RequestsDir + "/" + reqIDA + "/request.md":                             requestBody(headSHA),
		RequestsDir + "/" + reqIDA + "/comments/" + reqIDB + ".md":             "---\nauthor: wilbur\ncreated: 2026-10-22T23:00:00Z\n---\nOne question.\n",
		RequestsDir + "/" + reqIDA + "/approvals/" + reqIDD + ".md":            "---\nbase: main\nhead: " + headSHA + "\ncreated: 2026-10-22T23:10:00Z\n---\n",
		RequestsDir + "/" + reqIDA + "/comments/01M5JR2JK29KKMAA1T9MDNTRBZ.md": "---\nauthor: keenan\ncreated: 2026-10-22T23:05:00Z\n---\nEarlier.\n",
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
	if len(req.Approvals) != 1 || req.Approvals[0].Principal != reqIDD {
		t.Fatalf("approvals = %+v", req.Approvals)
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
			RequestsDir + "/" + reqIDA + "/request.md":                 requestBody(headSHA),
			RequestsDir + "/" + reqIDA + "/comments/" + reqIDB + ".md": c.body,
		})
		ve, ok := err.(*ValidationError)
		if !ok {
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
		RequestsDir + "/" + reqIDA + "/request.md": requestBody(headSHA),
		RequestsDir + "/" + reqIDA + "/review.md":  "---\nauthor: wilbur\ncreated: 2026-10-22T23:00:00Z\n---\nnote\n",
	})
	ve, ok := err.(*ValidationError)
	if !ok {
		t.Fatalf("accepted: %v", err)
	}
	joined := strings.Join(ve.Problems, "; ")
	for _, want := range []string{"review.md", "request.md", "approvals/", "comments/"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("refusal does not mention %q: %v", want, ve.Problems)
		}
	}
}

func TestCommentPaths(t *testing.T) {
	t.Parallel()
	path := RequestCommentPath(reqIDA, reqIDB)
	if path != "requests/"+reqIDA+"/comments/"+reqIDB+".md" {
		t.Fatalf("path = %q", path)
	}
	if !IsRequestCommentPath(path) {
		t.Fatal("a comment path was not recognised")
	}
	for _, other := range []string{
		"requests/" + reqIDA + "/request.md",
		"requests/" + reqIDA + "/approvals/" + reqIDB + ".md",
		"issues/" + reqIDA + "/comments/" + reqIDB + ".md",
	} {
		if IsRequestCommentPath(other) {
			t.Fatalf("%q was mistaken for a request comment", other)
		}
	}
}
