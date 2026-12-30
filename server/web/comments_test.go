package web

import (
	"testing"
	"time"

	"rodent.software/vole/metadata"
)

// The thread is derived from data a push can write, so the shapes that matter are
// the awkward ones: a reply to a reply, a reply to a deleted comment, a reply whose
// parent is gone, and a cycle nobody intended.

func ids(views []commentView) []string {
	out := make([]string, 0, len(views))
	for _, v := range views {
		out = append(out, v.ID)
	}
	return out
}

func TestThreadCommentsFlattensRepliesUnderTheRoot(t *testing.T) {
	comments := []commentView{
		{Comment: metadata.Comment{ID: "03", Author: "c", ReplyTo: "02"}},
		{Comment: metadata.Comment{ID: "01", Author: "a"}},
		{Comment: metadata.Comment{ID: "02", Author: "b", ReplyTo: "01"}},
	}
	thread := threadComments(comments)
	if len(thread) != 1 || thread[0].ID != "01" {
		t.Fatalf("roots = %v, want just 01", ids(thread))
	}
	// A reply to a reply is still shown under the root, and says what it answers.
	if got := ids(thread[0].Replies); len(got) != 2 || got[0] != "02" || got[1] != "03" {
		t.Fatalf("replies = %v, want [02 03]", got)
	}
	if thread[0].Replies[1].ReplyToName != "b" {
		t.Fatalf("ReplyToName = %q, want b", thread[0].Replies[1].ReplyToName)
	}
}

func TestThreadCommentsKeepsTombstones(t *testing.T) {
	comments := []commentView{
		{Comment: metadata.Comment{ID: "02", Author: "b", ReplyTo: "01"}},
	}
	thread := threadComments(comments)
	if len(thread) != 1 || thread[0].ID != "01" || !thread[0].Deleted {
		t.Fatalf("missing parent did not become a tombstone: %+v", thread)
	}
	if len(thread[0].Replies) != 1 || !thread[0].Replies[0].ReplyToDeleted {
		t.Fatalf("reply does not know its parent was deleted: %+v", thread[0].Replies)
	}
}

func TestThreadCommentsSurvivesCycles(t *testing.T) {
	// Two comments answering each other have no root. Neither may vanish, and the
	// walk must terminate.
	comments := []commentView{
		{Comment: metadata.Comment{ID: "01", ReplyTo: "02"}},
		{Comment: metadata.Comment{ID: "02", ReplyTo: "01"}},
		{Comment: metadata.Comment{ID: "03"}},
	}
	thread := threadComments(comments)
	seen := map[string]bool{}
	for _, root := range thread {
		seen[root.ID] = true
		for _, reply := range root.Replies {
			seen[reply.ID] = true
		}
	}
	for _, id := range []string{"01", "02", "03"} {
		if !seen[id] {
			t.Fatalf("comment %s disappeared from the thread: %+v", id, thread)
		}
	}
}

// A comment that answers itself is not a thread; it is a root.
func TestThreadCommentsTreatsASelfReplyAsARoot(t *testing.T) {
	thread := threadComments([]commentView{{Comment: metadata.Comment{ID: "01", ReplyTo: "01"}}})
	if len(thread) != 1 || thread[0].ID != "01" || len(thread[0].Replies) != 0 {
		t.Fatalf("self reply = %+v", thread)
	}
}

func TestThreadCommentsSortsByCreationTime(t *testing.T) {
	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	comments := []commentView{
		{Comment: metadata.Comment{ID: "z-root", Author: "late", Created: base.Add(2 * time.Hour)}},
		{Comment: metadata.Comment{ID: "a-root", Author: "early", Created: base.Add(time.Hour)}},
		{Comment: metadata.Comment{ID: "z-reply", ReplyTo: "a-root", Author: "second", Created: base.Add(4 * time.Hour)}},
		{Comment: metadata.Comment{ID: "a-reply", ReplyTo: "a-root", Author: "first", Created: base.Add(3 * time.Hour)}},
	}
	thread := threadComments(comments)
	if got := ids(thread); len(got) != 2 || got[0] != "a-root" || got[1] != "z-root" {
		t.Fatalf("roots = %v, want [a-root z-root]", got)
	}
	if got := ids(thread[0].Replies); len(got) != 2 || got[0] != "a-reply" || got[1] != "z-reply" {
		t.Fatalf("replies = %v, want [a-reply z-reply]", got)
	}
}

func TestThreadCommentsDatesMissingParentFromEarliestReply(t *testing.T) {
	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	comments := []commentView{
		{Comment: metadata.Comment{ID: "real-root", Author: "root", Created: base.Add(10 * time.Hour)}},
		{Comment: metadata.Comment{ID: "orphan-first", ReplyTo: "missing", Author: "first", Created: base.Add(11 * time.Hour)}},
		{Comment: metadata.Comment{ID: "other-root", Author: "other", Created: base.Add(12 * time.Hour)}},
		{Comment: metadata.Comment{ID: "orphan-second", ReplyTo: "missing", Author: "second", Created: base.Add(13 * time.Hour)}},
	}
	thread := threadComments(comments)
	if got := ids(thread); len(got) != 3 || got[0] != "real-root" || got[1] != "missing" || got[2] != "other-root" {
		t.Fatalf("roots = %v, want [real-root missing other-root]", got)
	}
	if !thread[1].Deleted {
		t.Fatalf("missing parent is not a tombstone: %+v", thread[1])
	}
	if got := ids(thread[1].Replies); len(got) != 2 || got[0] != "orphan-first" || got[1] != "orphan-second" {
		t.Fatalf("replies = %v, want [orphan-first orphan-second]", got)
	}
}
