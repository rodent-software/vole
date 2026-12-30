package index

// Comments live in one table for both kinds of entity: an issue comment and a
// change-request comment have the same file shape (author, created, body) and
// differ only in the entity they belong to, which is the (kind, parent) pair.
//
// The rows are here for search and for anything that pages through a thread
// without reading the branch. The ownership rule stays where it was: a comment
// belongs to its parent, so replacing the parent replaces its comments.

import (
	"database/sql"
	"time"

	"rodent.software/vole/metadata"
)

const (
	commentKindIssue   = "issue"
	commentKindRequest = "request"
)

// replaceComments replaces one entity's comments. Deleting before inserting is
// what makes an edit or a deletion visible; the caller has already replaced the
// entity's own row in the same transaction.
func replaceComments(tx execer, repoID, kind, parent, title string, comments []metadata.Comment) error {
	if _, err := tx.Exec(
		`DELETE FROM comments WHERE repo_id=? AND kind=? AND parent=?`,
		repoID, kind, parent); err != nil {
		return err
	}
	// The search rows for the thread go with the thread, so an edited or deleted
	// comment cannot survive in a query.
	if _, err := tx.Exec(
		`DELETE FROM search WHERE repo_id=? AND kind=? AND parent_id=?`,
		repoID, commentKindFor(kind), parent); err != nil {
		return err
	}
	for i := range comments {
		c := &comments[i]
		var path, side, blob string
		var line int
		if c.Anchor != nil {
			path, side, line, blob = c.Anchor.Path, c.Anchor.Side, c.Anchor.Line, c.Anchor.Blob
		}
		deleted := 0
		if c.Deleted {
			deleted = 1
		}
		if _, err := tx.Exec(
			`INSERT OR REPLACE INTO comments(repo_id, kind, parent, id, author, created, body,
			                                 reply_to, deleted, path, side, line, blob,
			                                 comment_kind, severity, head)
			 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			repoID, kind, parent, c.ID, c.Author, unixOrZero(c.Created), c.Body,
			c.ReplyTo, deleted, path, side, line, blob,
			c.Kind, c.Severity, c.Head); err != nil {
			return err
		}
		// The title is the parent's, so a result row can say what the comment is
		// on without a second read; a tombstone keeps no searchable body.
		if err := indexDocument(tx, repoID, commentKindFor(kind), c.ID, parent, title, c.Author, c.Body); err != nil {
			return err
		}
	}
	return nil
}

// CommentRow is one indexed comment. It is the shape a search result and a
// thread renderer both need; a tombstone keeps its row so replies still have a
// parent to point at.
type CommentRow struct {
	// Kind is the entity kind the comment belongs to ("issue" or "request").
	Kind        string
	CommentKind string
	Severity    string
	Head        string
	Parent      string
	ID          string
	Author      string
	Created     time.Time
	Body        string
	ReplyTo     string
	Deleted     bool
	Path        string
	Side        string
	Line        int
	Blob        string
}

// Comments returns one entity's comments in creation order. The detail pages
// read the entity from git today; this exists for the surfaces that only need
// the discussion, and for search.
func (s *Store) Comments(repoID, kind, parent string) ([]CommentRow, error) {
	rows, err := s.db.Query(
		`SELECT kind, comment_kind, severity, head, parent, id, author, created, body,
		        reply_to, deleted, path, side, line, blob
		 FROM comments WHERE repo_id=? AND kind=? AND parent=? ORDER BY created, id`,
		repoID, kind, parent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanComments(rows)
}

// CommentSummary is one comment as a feed names it: who, when, and which
// thread. It carries no body and no anchor.
type CommentSummary struct {
	Parent  string
	ID      string
	Author  string
	Created time.Time
}

// CommentSummaries returns every comment of one kind in a repository, for a feed
// that groups them by parent. It reads no body: a feed over the whole history
// must not pay for text it will not render.
func (s *Store) CommentSummaries(repoID, kind string) ([]CommentSummary, error) {
	rows, err := s.db.Query(
		`SELECT parent, id, author, created FROM comments
		 WHERE repo_id=? AND kind=? ORDER BY parent, created, id`,
		repoID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CommentSummary
	for rows.Next() {
		var c CommentSummary
		var created int64
		if err := rows.Scan(&c.Parent, &c.ID, &c.Author, &created); err != nil {
			return nil, err
		}
		c.Created = unixTime(created)
		out = append(out, c)
	}
	return out, rows.Err()
}

// scanComments reads the columns Comments selects.
func scanComments(rows *sql.Rows) ([]CommentRow, error) {
	var out []CommentRow
	for rows.Next() {
		var c CommentRow
		var created int64
		var deleted int
		if err := rows.Scan(&c.Kind, &c.CommentKind, &c.Severity, &c.Head,
			&c.Parent, &c.ID, &c.Author, &created, &c.Body,
			&c.ReplyTo, &deleted, &c.Path, &c.Side, &c.Line, &c.Blob); err != nil {
			return nil, err
		}
		c.Created = unixTime(created)
		c.Deleted = deleted != 0
		out = append(out, c)
	}
	return out, rows.Err()
}
