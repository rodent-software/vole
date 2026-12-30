package index

// One issue or change request, assembled from the derived rows for rendering.
//
// The detail pages used to read their record from git so a body could never be
// stale. They can read the index for the same reason the list pages do: the
// handler refreshes the repository at the start of the request (Ensure), so the
// rows describe the branch as of that commit. A write request does not use this
// path — it may have just changed the record — and neither does a server without
// an index; both keep reading git through metadata.

import (
	"database/sql"
	"errors"
	"strings"

	"rodent.software/vole/metadata"
)

// Issue returns one issue with its comments. The comments are in creation order,
// which is the order the thread renders.
func (s *Store) Issue(repoID, id string) (*metadata.Issue, error) {
	var (
		iss       metadata.Issue
		created   int64
		labels    string
		assignees string
	)
	err := s.db.QueryRow(
		`SELECT id, title, state, author, created, labels, assignees, body
		 FROM issues WHERE repo_id=? AND id=?`, repoID, id).
		Scan(&iss.ID, &iss.Title, &iss.State, &iss.Author, &created, &labels, &assignees, &iss.Description)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	iss.Created = unixTime(created)
	iss.Labels = splitList(labels)
	iss.Assignees = splitList(assignees)
	iss.Path = metadata.IssuesDir + "/" + id
	comments, err := s.Comments(repoID, commentKindIssue, id)
	if err != nil {
		return nil, err
	}
	iss.Comments = commentList(comments)
	return &iss, nil
}

// Request returns one change request with its closes, approvals and comments.
func (s *Store) Request(repoID, id string) (*metadata.Request, error) {
	var (
		req      metadata.Request
		created  int64
		mergedAt int64
	)
	err := s.db.QueryRow(
		`SELECT id, title, state, author, created, base, head, head_ref,
		        merged_base, merged_head, merged_by, merged_at, body
		 FROM requests WHERE repo_id=? AND id=?`, repoID, id).
		Scan(&req.ID, &req.Title, &req.State, &req.Author, &created, &req.Base, &req.Head,
			&req.HeadRef, &req.MergedBase, &req.MergedHead, &req.MergedBy, &mergedAt, &req.Description)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	req.Created = unixTime(created)
	req.MergedAt = unixTime(mergedAt)

	rows, err := s.db.Query(
		`SELECT issue_id FROM request_closes WHERE repo_id=? AND request_id=? ORDER BY position, issue_id`,
		repoID, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var issueID string
		if err := rows.Scan(&issueID); err != nil {
			rows.Close()
			return nil, err
		}
		req.Closes = append(req.Closes, issueID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = s.db.Query(
		`SELECT principal, head, base, created FROM request_approvals
		 WHERE repo_id=? AND request_id=? ORDER BY principal`, repoID, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			a       metadata.Approval
			created int64
		)
		if err := rows.Scan(&a.Principal, &a.Head, &a.Base, &created); err != nil {
			rows.Close()
			return nil, err
		}
		a.Created = unixTime(created)
		req.Approvals = append(req.Approvals, a)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	comments, err := s.Comments(repoID, commentKindRequest, id)
	if err != nil {
		return nil, err
	}
	req.Comments = commentList(comments)

	threadRows, err := s.db.Query(
		`SELECT comment_id, state, actor, head, created FROM request_threads
		 WHERE repo_id=? AND request_id=? ORDER BY comment_id`, repoID, id)
	if err != nil {
		return nil, err
	}
	for threadRows.Next() {
		var (
			ts      metadata.ThreadState
			created int64
		)
		if err := threadRows.Scan(&ts.Thread, &ts.State, &ts.By, &ts.Head, &created); err != nil {
			threadRows.Close()
			return nil, err
		}
		ts.Created = unixTime(created)
		if req.Threads == nil {
			req.Threads = map[string]metadata.ThreadState{}
		}
		req.Threads[ts.Thread] = ts
	}
	if err := threadRows.Err(); err != nil {
		threadRows.Close()
		return nil, err
	}
	threadRows.Close()
	return &req, nil
}

// AllApprovals returns every approval in a repository, keyed by request id. The
// activity feed needs all of them; a list page asks for the rows it shows instead.
func (s *Store) AllApprovals(repoID string) (map[string][]ApprovalRow, error) {
	rows, err := s.db.Query(
		`SELECT request_id, principal, head, base, created FROM request_approvals
		 WHERE repo_id=? ORDER BY request_id, principal`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]ApprovalRow{}
	for rows.Next() {
		var id string
		var a ApprovalRow
		var created int64
		if err := rows.Scan(&id, &a.Principal, &a.Head, &a.Base, &created); err != nil {
			return nil, err
		}
		a.Created = unixTime(created)
		out[id] = append(out[id], a)
	}
	return out, rows.Err()
}

// splitList decodes the \x1f-separated label and assignee columns.
func splitList(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x1f")
}

// commentList turns indexed rows back into the comment shape a page renders.
func commentList(rows []CommentRow) []metadata.Comment {
	if len(rows) == 0 {
		return nil
	}
	out := make([]metadata.Comment, 0, len(rows))
	for _, c := range rows {
		comment := metadata.Comment{
			ID: c.ID, Author: c.Author, Created: c.Created, Body: c.Body,
			ReplyTo: c.ReplyTo, Deleted: c.Deleted,
			Kind: c.CommentKind, Severity: c.Severity, Head: c.Head,
		}
		if c.Path != "" {
			comment.Anchor = &metadata.Anchor{Path: c.Path, Side: c.Side, Line: c.Line, Blob: c.Blob}
		}
		out = append(out, comment)
	}
	return out
}
