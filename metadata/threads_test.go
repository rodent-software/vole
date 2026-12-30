package metadata

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const (
	threadRootID  = "01M5JR2JK29KKMAA1T9MDNTRD1"
	threadReplyID = "01M5JR2JK29KKMAA1T9MDNTRD2"
)

func threadRequestBody() map[string]string {
	return map[string]string{
		ChangesDir + "/" + reqIDA + "/change.md": requestBody(headSHA),
	}
}

func TestCommentKindSeverityAndHeadRoundTrip(t *testing.T) {
	request := threadRequestBody()
	request[ChangesDir+"/"+reqIDA+"/comments/"+threadRootID+".md"] =
		"---\nauthor: keenan\ncreated: 2026-10-22T23:00:00Z\nkind: finding\nseverity: blocking\nhead: " + headSHA + "\npath: a.go\nside: new\nline: 2\nblob: " + sideSHA + "\n---\nFix this.\n"
	request[ChangesDir+"/"+reqIDA+"/comments/"+threadReplyID+".md"] =
		"---\nauthor: rodent-coder\ncreated: 2026-10-22T23:01:00Z\nreply_to: " + threadRootID + "\nkind: comment\nhead: " + headSHA + "\n---\nDone.\n"
	list, err := ParseRequests(request)
	if err != nil {
		t.Fatal(err)
	}
	root := list[0].Comments[0]
	if root.EffectiveKind() != CommentKindFinding || root.Severity != "blocking" || root.Head != headSHA {
		t.Fatalf("root = %+v", root)
	}
	reply := list[0].Comments[1]
	if reply.EffectiveKind() != CommentKindComment || reply.ReplyTo != threadRootID || reply.Head != headSHA {
		t.Fatalf("reply = %+v", reply)
	}
	// A legacy anchored comment with no kind is still a finding; a legacy
	// unanchored comment is discussion.
	legacy := Comment{Anchor: &Anchor{Path: "a.go", Side: "new", Line: 1, Blob: sideSHA}}
	if !legacy.IsFinding() || legacy.EffectiveKind() != CommentKindFinding {
		t.Fatalf("legacy anchored kind = %q", legacy.EffectiveKind())
	}
	if (&Comment{}).IsFinding() {
		t.Fatal("unanchored legacy comment read as a finding")
	}
	raw, err := RenderComment(&Comment{
		ID: threadRootID, Author: "keenan", Created: time.Date(2026, 10, 22, 23, 0, 0, 0, time.UTC),
		Body: "Fix this.\n", Kind: CommentKindFinding, Severity: "non-blocking", Head: headSHA,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"kind: finding", "head: " + headSHA} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("rendered comment missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(string(raw), "severity") {
		t.Fatalf("rendered comment still writes legacy severity:\n%s", raw)
	}
}

func TestCommentKindValidation(t *testing.T) {
	cases := []struct{ name, extra, want string }{
		{"bad kind", "kind: note\n", "kind must be"},
		{"bad severity", "severity: urgent\n", "severity must be"},
		{"severity on comment", "kind: comment\nseverity: blocking\n", "severity only belongs on a finding"},
		{"bad head", "head: abc123\n", "head must be the full 40-character"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := threadRequestBody()
			request[ChangesDir+"/"+reqIDA+"/comments/"+threadRootID+".md"] =
				"---\nauthor: keenan\ncreated: 2026-10-22T23:00:00Z\n" + tc.extra + "---\nBody.\n"
			_, err := ParseRequests(request)
			var ve *ValidationError
			if !errors.As(err, &ve) || !strings.Contains(strings.Join(ve.Problems, "; "), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestThreadStateParsingAndValidation(t *testing.T) {
	base := func(kind string, anchor string) map[string]string {
		request := threadRequestBody()
		request[ChangesDir+"/"+reqIDA+"/comments/"+threadRootID+".md"] =
			"---\nauthor: keenan\ncreated: 2026-10-22T23:00:00Z\nkind: " + kind + "\n" + anchor + "---\nBody.\n"
		return request
	}
	ans := "path: a.go\nside: new\nline: 1\nblob: " + sideSHA + "\n"
	withState := func(request map[string]string, body string) map[string]string {
		request[ChangesDir+"/"+reqIDA+"/threads/"+threadRootID+".md"] = body
		return request
	}
	valid := withState(base("finding", ans),
		"---\nstate: resolved\nby: rodent-reviewer\nhead: "+headSHA+"\ncreated: 2026-10-22T23:05:00Z\n---\n")
	list, err := ParseRequests(valid)
	if err != nil {
		t.Fatal(err)
	}
	ts := list[0].Threads[threadRootID]
	if ts.State != ThreadResolved || ts.By != "rodent-reviewer" || ts.Head != headSHA {
		t.Fatalf("thread state = %+v", ts)
	}
	if got := RequestThreadPath(reqIDA, threadRootID); got != ChangesDir+"/"+reqIDA+"/threads/"+threadRootID+".md" || !IsRequestThreadPath(got) {
		t.Fatalf("thread path = %q", got)
	}
	if id, root, ok := RequestThreadIDs(RequestThreadPath(reqIDA, threadRootID)); !ok || id != reqIDA || root != threadRootID {
		t.Fatalf("thread ids = %q %q %v", id, root, ok)
	}
	cases := []struct {
		name   string
		kind   string
		anchor string
		body   string
		noRoot bool
		want   string
	}{
		{"missing root", "finding", ans, "---\nstate: resolved\nby: keenan\nhead: " + headSHA + "\ncreated: 2026-10-22T23:05:00Z\n---\n", true, "missing comment"},
		{"plain comment", "comment", "", "---\nstate: resolved\nby: keenan\nhead: " + headSHA + "\ncreated: 2026-10-22T23:05:00Z\n---\n", false, "only a finding"},
		{"bad state", "finding", ans, "---\nstate: closed\nby: keenan\nhead: " + headSHA + "\ncreated: 2026-10-22T23:05:00Z\n---\n", false, "state must be"},
		{"missing by", "finding", ans, "---\nstate: resolved\nhead: " + headSHA + "\ncreated: 2026-10-22T23:05:00Z\n---\n", false, "by is required"},
		{"bad head", "finding", ans, "---\nstate: resolved\nby: keenan\nhead: abc\ncreated: 2026-10-22T23:05:00Z\n---\n", false, "head must be"},
		{"bad created", "finding", ans, "---\nstate: resolved\nby: keenan\nhead: " + headSHA + "\ncreated: yesterday\n---\n", false, "created must be RFC3339"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := base(tc.kind, tc.anchor)
			if !tc.noRoot {
				withState(request, tc.body)
			} else {
				request[ChangesDir+"/"+reqIDA+"/comments/"+threadRootID+".md"] = "---\nauthor: keenan\ncreated: 2026-10-22T23:00:00Z\nkind: finding\npath: a.go\nside: new\nline: 1\nblob: " + sideSHA + "\n---\nBody.\n"
				// Put a state on a second synthetic comment id with no matching comment.
				request[ChangesDir+"/"+reqIDA+"/threads/"+threadReplyID+".md"] = tc.body
			}
			_, err := ParseRequests(request)
			var ve *ValidationError
			if !errors.As(err, &ve) || !strings.Contains(strings.Join(ve.Problems, "; "), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSetRequestThreadStateWritesResolution(t *testing.T) {
	g := writeRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Thread test", "body", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "feature"
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	finding, err := NewRequestComment("Fix this", "rodent-reviewer", now)
	if err != nil {
		t.Fatal(err)
	}
	finding.Kind = CommentKindFinding
	finding.Head = headSHA
	finding.Anchor = &Anchor{Path: "a.go", Side: "new", Line: 1, Blob: sideSHA}
	if err := AddRequestComment(g, req.ID, finding, "rodent-reviewer"); err != nil {
		t.Fatal(err)
	}
	plain, err := NewRequestComment("Note", "keenan", now)
	if err != nil {
		t.Fatal(err)
	}
	plain.Kind = CommentKindComment
	plain.Head = headSHA
	if err := AddRequestComment(g, req.ID, plain, "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetRequestThreadState(g, req.ID, plain.ID, ThreadResolved, "rodent-reviewer", now); err == nil || !strings.Contains(err.Error(), "not a finding") {
		t.Fatalf("resolving comment err = %v", err)
	}
	if _, err := SetRequestThreadState(g, req.ID, finding.ID, ThreadResolved, "rodent-reviewer", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	stored, err := GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	ts, ok := stored.Threads[finding.ID]
	if !ok || ts.State != ThreadResolved || ts.By != "rodent-reviewer" || ts.Head != headSHA {
		t.Fatalf("stored thread state = %+v", stored.Threads)
	}
	// Resolving an already resolved finding is a no-op.
	again, err := SetRequestThreadState(g, req.ID, finding.ID, ThreadResolved, "rodent-reviewer", now.Add(2*time.Minute))
	if err != nil || again == nil {
		t.Fatalf("idempotent resolve = %+v, %v", again, err)
	}
	if _, err := SetRequestThreadState(g, req.ID, finding.ID, ThreadOpen, "rodent-reviewer", now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	stored, _ = GetRequest(g, req.ID)
	if stored.Threads[finding.ID].State != ThreadOpen {
		t.Fatalf("reopened state = %+v", stored.Threads[finding.ID])
	}
}
