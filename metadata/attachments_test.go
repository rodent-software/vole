package metadata

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/lfs"
)

func TestParseAttachments(t *testing.T) {
	t.Parallel()
	oid := strings.Repeat("a", 64)
	ptr := string(lfs.Pointer{OID: oid, Size: 12}.Encode())
	contents := validContents()
	contents["issues/"+idA+"/attachments/screenshot.png"] = ptr
	contents["issues/"+idA+"/comments/"+idB+"/attachments/log.txt"] = ptr

	list, err := ParseIssues(contents)
	if err != nil {
		t.Fatalf("ParseIssues: %v", err)
	}
	iss := list[0]
	if len(iss.Attachments) != 1 || iss.Attachments[0].Name != "screenshot.png" || iss.Attachments[0].OID != oid {
		t.Fatalf("issue attachments = %+v", iss.Attachments)
	}
	if len(iss.Comments[0].Attachments) != 1 || iss.Comments[0].Attachments[0].Name != "log.txt" {
		t.Fatalf("comment attachments = %+v", iss.Comments[0].Attachments)
	}
}

func TestAttachmentMustBePointerAndBelongToAComment(t *testing.T) {
	t.Parallel()
	contents := validContents()
	contents["issues/"+idA+"/attachments/note.txt"] = "not a pointer\n"
	if _, err := ParseIssues(contents); err == nil || !strings.Contains(err.Error(), "git-lfs pointer") {
		t.Fatalf("non-pointer accepted: %v", err)
	}

	contents = validContents()
	ptr := string(lfs.Pointer{OID: strings.Repeat("b", 64), Size: 1}.Encode())
	contents["issues/"+idA+"/comments/01M5JR2JK29KKMAA1T9MDNTPBZ/attachments/a.txt"] = ptr
	if _, err := ParseIssues(contents); err == nil || !strings.Contains(err.Error(), "missing comment") {
		t.Fatalf("orphan attachment accepted: %v", err)
	}
}

func TestCreateIssueAndCommentWriteAttachmentPointers(t *testing.T) {
	t.Parallel()
	g := writeRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	oid := strings.Repeat("c", 64)
	iss, err := NewIssue("Attached", "body\n", "keenan", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	iss.Attachments = []Attachment{{Name: "a.txt", OID: oid, Size: 4}}
	if err := CreateIssue(g, iss, "keenan"); err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	raw, err := g.BlobAt(Ref, IssueAttachmentPath(iss.ID, "a.txt"))
	if err != nil {
		t.Fatalf("pointer missing: %v", err)
	}
	if _, ok := lfs.ParsePointer(raw); !ok {
		t.Fatalf("attachment is not a pointer: %q", raw)
	}

	comment, err := NewIssueComment("see file", "keenan", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	comment.Attachments = []Attachment{{Name: "log.txt", OID: oid, Size: 4}}
	if err := AddIssueComment(g, iss.ID, comment, "keenan"); err != nil {
		t.Fatalf("AddIssueComment: %v", err)
	}
	if _, err := g.BlobAt(Ref, IssueCommentAttachmentPath(iss.ID, comment.ID, "log.txt")); err != nil {
		t.Fatalf("comment pointer missing: %v", err)
	}
	if _, err := DeleteIssueComment(g, iss.ID, comment.ID, "keenan"); err != nil {
		t.Fatalf("DeleteIssueComment: %v", err)
	}
	if _, err := g.BlobAt(Ref, IssueCommentAttachmentPath(iss.ID, comment.ID, "log.txt")); err == nil {
		t.Fatal("deleting a comment kept its attachment pointer")
	}
}

func TestRequestAttachmentRoundTrip(t *testing.T) {
	t.Parallel()
	contents := map[string]string{
		ChangesDir + "/" + reqIDA + "/change.md":                                    requestBody(headSHA),
		ChangesDir + "/" + reqIDA + "/attachments/diff.patch":                       string(lfs.Pointer{OID: strings.Repeat("d", 64), Size: 9}.Encode()),
		ChangesDir + "/" + reqIDA + "/comments/" + reqIDB + ".md":                   "---\nauthor: wilbur\ncreated: 2026-10-22T23:00:00Z\n---\nlook\n",
		ChangesDir + "/" + reqIDA + "/comments/" + reqIDB + "/attachments/shot.png": string(lfs.Pointer{OID: strings.Repeat("e", 64), Size: 7}.Encode()),
	}
	list, err := ParseRequests(contents)
	if err != nil {
		t.Fatalf("ParseRequests: %v", err)
	}
	if len(list[0].Attachments) != 1 || list[0].Attachments[0].Name != "diff.patch" {
		t.Fatalf("request attachments = %+v", list[0].Attachments)
	}
	if len(list[0].Comments[0].Attachments) != 1 || list[0].Comments[0].Attachments[0].Name != "shot.png" {
		t.Fatalf("comment attachments = %+v", list[0].Comments[0].Attachments)
	}
}

func TestWriteAttachmentsRequiresOwner(t *testing.T) {
	t.Parallel()
	g := writeRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	iss, err := NewIssue("Attached", "", "keenan", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateIssue(g, iss, "keenan"); err != nil {
		t.Fatal(err)
	}
	arts := []Attachment{{Name: "x.txt", OID: strings.Repeat("f", 64), Size: 1}}
	if err := WriteIssueAttachments(g, iss.ID, "", arts, "attach", "keenan"); err != nil {
		t.Fatalf("WriteIssueAttachments: %v", err)
	}
	if err := WriteIssueAttachments(g, iss.ID, idC, arts, "attach", "keenan"); err == nil {
		t.Fatal("attached to a missing comment")
	}
}
