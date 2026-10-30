package index

// The activity feed as a SQL stream.
//
// The feed used to be built in memory from every source row, sorted, and then
// sliced to a page, so a page cost the whole history. The sources are rows in
// this package, so the stream is a UNION over them, ordered and limited by the
// database; only the page's rows come back to the caller.
//
// Releases are not rows here: a tag is a ref, so the caller reads those from git
// and merges them. Everything this file selects is derived metadata.

import (
	"strings"
)

// ActivityRow is one feed event as the database returns it. The SQL event names
// and the fields the renderer needs are the whole contract.
type ActivityRow struct {
	RepoID    string
	Event     string // issue_open | issue_comment | request_open | request_comment | approval | state_issue | state_request
	ID        string
	Parent    string
	Title     string
	Actor     string
	Assignees string
	State     string
	At        int64
}

// activityCTE is one row per feed event: issues and changes opened, their
// comments and approvals, and the state changes in the branch's history. The
// title and assignees come from the current entity, which is what the feed has
// always shown; an entity that was deleted takes its events with it (inner joins).
const activityCTE = `WITH ev AS (
  SELECT i.repo_id, 'issue_open' AS event, i.id AS id, '' AS parent, i.created AS at,
         i.author AS actor, i.title AS title, i.assignees AS assignees, '' AS state
  FROM issues i
  UNION ALL
  SELECT c.repo_id, 'issue_comment', c.id, c.parent, c.created, c.author, i.title, i.assignees, ''
  FROM comments c JOIN issues i ON i.repo_id = c.repo_id AND i.id = c.parent
  WHERE c.kind = 'issue'
  UNION ALL
  SELECT r.repo_id, 'request_open', r.id, '', r.created, r.author, r.title, '', ''
  FROM requests r
  UNION ALL
  SELECT c.repo_id, 'request_comment', c.id, c.parent, c.created, c.author, r.title, '', ''
  FROM comments c JOIN requests r ON r.repo_id = c.repo_id AND r.id = c.parent
  WHERE c.kind = 'request'
  UNION ALL
  SELECT a.repo_id, 'approval', a.request_id, '', a.created, a.principal, r.title, '', ''
  FROM request_approvals a JOIN requests r ON r.repo_id = a.repo_id AND r.id = a.request_id
  UNION ALL
  SELECT s.repo_id, 'state_issue', s.id, '', s.at, s.actor, i.title, i.assignees, s.state
  FROM state_changes s JOIN issues i ON i.repo_id = s.repo_id AND i.id = s.id
  WHERE s.kind = 'issue'
  UNION ALL
  SELECT s.repo_id, 'state_request', s.id, '', s.at, s.actor, r.title, '', s.state
  FROM state_changes s JOIN requests r ON r.repo_id = s.repo_id AND r.id = s.id
  WHERE s.kind = 'request'
) `

// activityFilter builds the WHERE clause the count and the page share. Kind picks
// the event types. A release has no SQL rows at all and is the caller's tag read.
func activityFilter(repoIDs []string, kind, actor, assignee string) (string, []any) {
	conds := []string{`repo_id IN (` + questionMarks(len(repoIDs)) + `)`}
	args := make([]any, 0, len(repoIDs)+2)
	for _, id := range repoIDs {
		args = append(args, id)
	}
	switch kind {
	case "issue":
		conds = append(conds, `event IN ('issue_open','issue_comment','state_issue')`)
	case "change":
		conds = append(conds, `event IN ('request_open','request_comment','approval','state_request')`)
	}
	if actor != "" {
		conds = append(conds, `actor = ?`)
		args = append(args, actor)
	}
	if assignee != "" {
		// Only issue events carry assignees. The column is a \x1f-joined list;
		// char(31) keeps the delimiter out of the query text.
		conds = append(conds,
			`event IN ('issue_open','issue_comment','state_issue')`,
			`instr(char(31)||assignees||char(31), char(31)||?||char(31)) > 0`)
		args = append(args, assignee)
	}
	return strings.Join(conds, " AND "), args
}

// ActivityCount is how many events the filters select, before paging.
func (s *Store) ActivityCount(repoIDs []string, kind, actor, assignee string) (int, error) {
	if kind == "release" || len(repoIDs) == 0 {
		return 0, nil
	}
	where, args := activityFilter(repoIDs, kind, actor, assignee)
	var n int
	err := s.db.QueryRow(activityCTE+`SELECT COUNT(*) FROM ev WHERE `+where, args...).Scan(&n)
	return n, err
}

// Activity reads the first limit events the filters select, newest first. It is
// asked for the first event of the page, not the page itself, because the caller
// merges the tag events in after the query; the extra rows keep that merge exact
// when a release falls inside the page.
func (s *Store) Activity(repoIDs []string, kind, actor, assignee string, limit int) ([]ActivityRow, error) {
	if kind == "release" || len(repoIDs) == 0 || limit <= 0 {
		return nil, nil
	}
	where, args := activityFilter(repoIDs, kind, actor, assignee)
	args = append(args, limit)
	q := activityCTE + `SELECT repo_id, event, id, parent, at, actor, title, assignees, state
	      FROM ev WHERE ` + where + `
	      ORDER BY at DESC, event, id, parent LIMIT ?`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActivityRow
	for rows.Next() {
		var r ActivityRow
		if err := rows.Scan(&r.RepoID, &r.Event, &r.ID, &r.Parent, &r.At, &r.Actor,
			&r.Title, &r.Assignees, &r.State); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// questionMarks renders "?,?,?" for an IN clause.
func questionMarks(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
