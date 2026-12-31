package metadata

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/lfs"
)

func TestMigrateReviewFormatMovesLegacyFindingsInOneCommit(t *testing.T) {
	g := newRequestRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	req, err := NewRequest("Legacy change", "body\n", "keenan", "main", headSHA, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	rootID := "01M5JR2JK29KKMAA1T9MDNTRZ1"
	replyID := "01M5JR2JK29KKMAA1T9MDNTRZ2"
	discID := "01M5JR2JK29KKMAA1T9MDNTRZ3"
	legacyRoot := "---\nauthor: rodent-reviewer\ncreated: 2026-11-02T12:00:00Z\nkind: finding\nseverity: blocking\nhead: " + headSHA + "\npath: a.go\nside: new\nline: 2\nblob: " + sideSHA + "\n---\nFix this.\n"
	legacyReply := "---\nauthor: rodent-coder\ncreated: 2026-11-02T12:01:00Z\nreply_to: " + rootID + "\nhead: " + headSHA + "\n---\nFixed.\n"
	legacyNote := "---\nauthor: keenan\ncreated: 2026-11-02T12:02:00Z\nkind: comment\nhead: " + headSHA + "\n---\nDiscussion.\n"
	thread := "---\nstate: resolved\nby: rodent-reviewer\nhead: " + headSHA + "\ncreated: 2026-11-02T12:03:00Z\n---\n"
	attPath := ChangesDir + "/" + req.ID + "/comments/" + rootID + "/attachments/shot.txt"
	if _, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		files[ChangesDir+"/"+req.ID+"/comments/"+rootID+".md"] = []byte(legacyRoot)
		files[ChangesDir+"/"+req.ID+"/comments/"+replyID+".md"] = []byte(legacyReply)
		files[ChangesDir+"/"+req.ID+"/comments/"+discID+".md"] = []byte(legacyNote)
		files[ChangesDir+"/"+req.ID+"/threads/"+rootID+".md"] = []byte(thread)
		files[attPath] = lfs.Pointer{OID: strings.Repeat("a", 64), Size: 4}.Encode()
		return nil
	}, "legacy fixture", "keenan"); err != nil {
		t.Fatal(err)
	}
	before, _ := g.RevParse(Ref)
	dry, err := MigrateReviewFormat(g, "keenan", true)
	if err != nil {
		t.Fatal(err)
	}
	if !dry.Changed || dry.ReviewsCreated != 1 || dry.CommentsMoved != 2 || dry.AttachmentsMoved != 1 || dry.DiscussionRewritten != 1 {
		t.Fatalf("dry run report = %+v", dry)
	}
	if after, _ := g.RevParse(Ref); after != before {
		t.Fatal("dry run moved the ref")
	}
	report, err := MigrateReviewFormat(g, "keenan", false)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Changed || report.Commit == "" {
		t.Fatalf("report = %+v", report)
	}
	loaded, err := GetRequest(g, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Reviews) != 1 || loaded.Reviews[0].ID != rootID || len(loaded.Reviews[0].Comments) != 2 {
		t.Fatalf("migrated request = %+v", loaded)
	}
	if loaded.Reviews[0].Comments[0].ID != rootID || loaded.Reviews[0].Comments[0].Anchor == nil || len(loaded.Reviews[0].Comments[0].Attachments) != 1 {
		t.Fatalf("migrated root comment = %+v", loaded.Reviews[0].Comments[0])
	}
	if len(loaded.Comments) != 1 || loaded.Comments[0].ID != discID || loaded.Comments[0].Kind != "" || loaded.Comments[0].Head != "" {
		t.Fatalf("discussion comment = %+v", loaded.Comments)
	}
	if ts := loaded.Threads[rootID]; ts.State != ThreadResolved {
		t.Fatalf("thread state = %+v", ts)
	}
	if len(loaded.OpenReviewThreads()) != 0 {
		t.Fatalf("open threads = %v", loaded.OpenReviewThreads())
	}
	// Idempotent second pass.
	again, err := MigrateReviewFormat(g, "keenan", false)
	if err != nil {
		t.Fatal(err)
	}
	if again.Changed {
		t.Fatalf("second pass reported a change: %+v", again)
	}
}
