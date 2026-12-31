package index

// The indexed view of change requests: enough to list, filter, link and count,
// not enough to render the conversation. The detail page still reads the request
// from git, so a body on that page is never a stale copy.
//
// A request is one row plus two sets: the issues it promises to close, and the
// approvals that name a head and base. Both live in their own tables because a
// list that shows "2/1 approvals" has to compare them with the request's current
// head, and a backlink has to find the request from the issue.

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// RequestRow is one indexed request. Comments is a count: the rows themselves
// are in the comments table.
type RequestRow struct {
	ID      string
	Title   string
	State   string
	Author  string
	Created time.Time
	// Updated is when the metadata branch last touched the request: an edit of
	// its body or target, a comment, or an approval. The branch keeps no such
	// field, so the index dates it from the commits, exactly like an issue.
	Updated      time.Time
	Base         string
	Head         string
	HeadRef      string
	CommentCount int
	// Number is the `#42` alias from entity_numbers, or 0 when the branch has not
	// been numbered yet.
	Number int
}

// RequestFilter narrows a request list. Empty fields are ignored; State "all"
// means every state.
type RequestFilter struct {
	State string
	Query string
	// Limit caps the rows when it is positive; the overview's sidebar says how
	// many it shows and does not need the rest of the queue.
	Limit int
}

const requestSelect = `SELECT r.id, r.title, r.state, r.author, r.created, r.updated, r.base, r.head, r.head_ref,
	             r.comments, COALESCE(n.number, 0)
	      FROM requests r
	      LEFT JOIN entity_numbers n ON n.repo_id = r.repo_id AND n.id = r.id`

// RequestsFollowing reports whether an open request follows branch, and whether that
// answer can be trusted.
//
// It exists so a push to a branch nobody is proposing from does not read the metadata
// branch: the answer is one indexed row rather than the whole tree, and that push is
// the common case by a wide margin. ok is false when the rows were built from a
// different metadata commit than the branch is at now — a push that landed while the
// index was behind, or a repository the index has not seen. A caller that must not
// miss a follower reads that as "possibly", because a sync that does not happen is not
// repaired by anything afterwards.
func (s *Store) RequestsFollowing(m *repo.Meta, branch string) (follows, ok bool, err error) {
	var stored string
	if err := s.db.QueryRow(`SELECT issues_sha FROM repos WHERE id=?`, m.ID).Scan(&stored); err != nil {
		return false, false, err
	}
	current, err := m.Git().RefCommit(metadata.Ref)
	if err != nil {
		return false, false, err
	}
	if stored != current {
		return false, false, nil
	}
	var one int
	err = s.db.QueryRow(`SELECT 1 FROM requests WHERE repo_id=? AND state='open' AND head_ref=? LIMIT 1`,
		m.ID, branch).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, true, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, true, nil
}

// Requests returns a repo's indexed requests, most recently updated first within
// each state, with open ones ahead of merged and closed. That is the order the
// list page shows, so paging does not have to re-sort what the database already
// ordered.
func (s *Store) Requests(repoID string, f RequestFilter) ([]RequestRow, error) {
	q := requestSelect + `
	      WHERE r.repo_id=?`
	args := []any{repoID}
	if f.State != "" && f.State != "all" {
		q += ` AND r.state=?`
		args = append(args, f.State)
	}
	if term := strings.TrimSpace(f.Query); term != "" {
		like := "%" + term + "%"
		q += ` AND (r.title LIKE ? OR r.body LIKE ? OR r.author LIKE ?)`
		args = append(args, like, like, like)
	}
	q += ` ORDER BY CASE WHEN r.state='open' THEN 0 ELSE 1 END, r.updated DESC, r.id DESC`
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRequestRows(rows)
}

// RequestsByID returns the indexed rows for the named requests, keyed by id. An
// issue page asks for the changes that link to it, and it needs the same facts a
// list row shows rather than each request's conversation.
func (s *Store) RequestsByID(repoID string, ids []string) (map[string]RequestRow, error) {
	out := make(map[string]RequestRow, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(ids)+1)
	args = append(args, repoID)
	for _, id := range ids {
		args = append(args, id)
	}
	q := requestSelect + ` WHERE r.repo_id=? AND r.id IN (?` + strings.Repeat(",?", len(ids)-1) + `)`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list, err := scanRequestRows(rows)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		out[r.ID] = r
	}
	return out, nil
}

func scanRequestRows(rows *sql.Rows) ([]RequestRow, error) {
	var out []RequestRow
	for rows.Next() {
		var r RequestRow
		var created, updated int64
		if err := rows.Scan(&r.ID, &r.Title, &r.State, &r.Author, &created, &updated, &r.Base,
			&r.Head, &r.HeadRef, &r.CommentCount, &r.Number); err != nil {
			return nil, err
		}
		r.Created = unixTime(created)
		r.Updated = unixTime(updated)
		out = append(out, r)
	}
	return out, rows.Err()
}

// requestTouchTimes maps the paths one `git log` touched to the requests they
// belong to, keeping the newest commit time per request. rev may be a commit
// range, so an incremental refresh only reads the commits it has not applied.
func requestTouchTimes(g *git.Repo, rev string) (map[string]int64, error) {
	touched, err := g.TouchTimes(rev, metadata.ChangesDir)
	if err != nil {
		return nil, err
	}
	times := make(map[string]int64, len(touched))
	for path, when := range touched {
		id, ok := metadata.RequestIDFromPath(path)
		if !ok {
			if info, attached := metadata.ParseRequestAttachmentPath(path); attached {
				id, ok = info.ID, true
			}
		}
		if !ok {
			continue
		}
		if when > times[id] {
			times[id] = when
		}
	}
	return times, nil
}

// RequestCount returns the requests in one state. An empty state, or "all",
// counts every request. The repository header uses it for the open badge, which
// every page shows.
func (s *Store) RequestCount(repoID, state string) (int, error) {
	q := `SELECT COUNT(*) FROM requests WHERE repo_id=?`
	args := []any{repoID}
	if state != "" && state != "all" {
		q += ` AND state=?`
		args = append(args, state)
	}
	var n int
	err := s.db.QueryRow(q, args...).Scan(&n)
	return n, err
}

// RequestCounts returns the totals the list page's chips show. One query, so the
// four numbers cannot describe four different moments.
func (s *Store) RequestCounts(repoID string) (open, merged, closed, total int, err error) {
	rows, err := s.db.Query(`SELECT state, COUNT(*) FROM requests WHERE repo_id=? GROUP BY state`, repoID)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			return 0, 0, 0, 0, err
		}
		total += n
		switch state {
		case "open":
			open = n
		case "merged":
			merged = n
		default:
			// A state the format does not define still counts somewhere, so the
			// chips add up to the total the All chip shows.
			closed += n
		}
	}
	return open, merged, closed, total, rows.Err()
}

// ApprovalRow is one approval as the index stores it. The list page compares
// Head and Base with the request's current pair, so an approval of what was
// pushed yesterday stops counting without being deleted.
type ApprovalRow struct {
	Principal string
	Head      string
	Base      string
	Created   time.Time
}

// Approvals returns the approvals for the named requests, keyed by request id.
// A list page asks for the rows it is about to show, not for every approval in
// the repository.
func (s *Store) Approvals(repoID string, requestIDs []string) (map[string][]ApprovalRow, error) {
	out := map[string][]ApprovalRow{}
	if len(requestIDs) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(requestIDs)+1)
	args = append(args, repoID)
	for _, id := range requestIDs {
		args = append(args, id)
	}
	q := `SELECT request_id, principal, head, base, created FROM request_approvals
	      WHERE repo_id=? AND request_id IN (?` + strings.Repeat(",?", len(requestIDs)-1) + `)
	      ORDER BY request_id, principal`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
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

// Closes returns the requests that promise to close an issue. It is the reverse
// of a request's closes list, and it is what an issue page can show without
// reading every change.
func (s *Store) Closes(repoID, issueID string) ([]string, error) {
	rows, err := s.db.Query(
		`SELECT request_id FROM request_closes WHERE repo_id=? AND issue_id=? ORDER BY request_id`,
		repoID, issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// insertRequest writes the row and its sets. The caller decides whether it
// replaces an existing request, so this stays one shape for the rebuild and the
// incremental refresh alike.
//
// updated is when the branch last touched the request directory, passed in
// because the request has no such field: the commit that changed it carries the
// time.
func insertRequest(tx execer, repoID string, req *metadata.Request, updated int64) error {
	if created := unixOrZero(req.Created); updated < created {
		updated = created
	}
	if _, err := tx.Exec(
		`INSERT INTO requests(repo_id, id, title, state, author, created, updated, base, head, head_ref,
		                     merged_base, merged_head, merged_by, merged_at, body, comments)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		repoID, req.ID, req.Title, req.State, req.Author, unixOrZero(req.Created), updated,
		req.Base, req.Head, req.HeadRef, req.MergedBase, req.MergedHead, req.MergedBy,
		unixOrZero(req.MergedAt), req.Description, len(req.Comments)+len(req.AllReviewComments()),
	); err != nil {
		return err
	}
	for i, id := range req.Closes {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO request_closes(repo_id, request_id, issue_id, position) VALUES(?,?,?,?)`,
			repoID, req.ID, id, i); err != nil {
			return err
		}
	}
	for _, a := range req.Approvals {
		if _, err := tx.Exec(
			`INSERT OR REPLACE INTO request_approvals(repo_id, request_id, principal, head, base, created)
			 VALUES(?,?,?,?,?,?)`,
			repoID, req.ID, a.Principal, a.Head, a.Base, unixOrZero(a.Created)); err != nil {
			return err
		}
	}
	return indexDocument(tx, repoID, KindRequest, req.ID, "", req.Title, req.Author, req.Description)
}

// replaceRequestThreads replaces one request's finding resolution records. The
// metadata branch stores them beside the request, so replacing the request's
// directory replaces its thread map too.
func replaceRequestThreads(tx execer, repoID, requestID string, threads map[string]metadata.ThreadState) error {
	if _, err := tx.Exec(
		`DELETE FROM request_threads WHERE repo_id=? AND request_id=?`,
		repoID, requestID); err != nil {
		return err
	}
	for commentID, ts := range threads {
		if _, err := tx.Exec(
			`INSERT OR REPLACE INTO request_threads(repo_id, request_id, comment_id, state, actor, head, created)
			 VALUES(?,?,?,?,?,?,?)`,
			repoID, requestID, commentID, ts.State, ts.By, ts.Head, unixOrZero(ts.Created)); err != nil {
			return err
		}
	}
	return nil
}

// deleteRequest removes one request's rows. Approvals, closes and review thread
// state of a request are part of the request, so they go with it; the `#42`
// number does not, because a number is spent for good once history assigned it.
func deleteRequest(tx execer, repoID, id string) error {
	for _, q := range []string{
		`DELETE FROM requests WHERE repo_id=? AND id=?`,
		`DELETE FROM request_closes WHERE repo_id=? AND request_id=?`,
		`DELETE FROM request_approvals WHERE repo_id=? AND request_id=?`,
		`DELETE FROM request_threads WHERE repo_id=? AND request_id=?`,
		`DELETE FROM comments WHERE repo_id=? AND kind='request' AND parent=?`,
	} {
		if _, err := tx.Exec(q, repoID, id); err != nil {
			return err
		}
	}
	return deleteDocuments(tx, repoID, KindRequest, id)
}

// unixOrZero keeps an absent timestamp as 0 rather than the Unix time of the
// zero Time, which would read back as 1754.
func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}
