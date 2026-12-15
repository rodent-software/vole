package index

import (
	"database/sql"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// insertIssue writes the row and filter tables for one issue. The caller decides
// whether it is replacing an existing issue, so this stays one shape used by the
// full rebuild and the incremental refresh alike.
//
// updated is when the branch last touched the issue directory. It is passed in
// rather than read from the issue, which has no such field: the commit that
// changed the file carries the time.
func insertIssue(tx execer, repoID string, iss *metadata.Issue, updated int64) error {
	// An issue nobody has touched since it was filed still had one moment of
	// activity. A commit dated before its own frontmatter is a fixture or a skewed
	// clock, and reporting an update older than the opening would read as a bug.
	if created := iss.Created.Unix(); updated < created {
		updated = created
	}
	if _, err := tx.Exec(
		`INSERT INTO issues(repo_id, id, title, state, author, created, updated, labels, assignees, comments, body)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		repoID, iss.ID, iss.Title, iss.State, iss.Author,
		iss.Created.Unix(), updated, strings.Join(iss.Labels, "\x1f"), strings.Join(iss.Assignees, "\x1f"),
		len(iss.Comments), iss.Description,
	); err != nil {
		return err
	}
	for _, l := range iss.Labels {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO issue_labels(repo_id, issue_id, label) VALUES(?,?,?)`,
			repoID, iss.ID, l); err != nil {
			return err
		}
	}
	for _, a := range iss.Assignees {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO issue_assignees(repo_id, issue_id, assignee) VALUES(?,?,?)`,
			repoID, iss.ID, a); err != nil {
			return err
		}
	}
	return indexDocument(tx, repoID, KindIssue, iss.ID, "", iss.Title, iss.Author, iss.Description)
}

// deleteIssue removes one issue's rows without touching its number. A number is
// spent for good once history assigned it.
func deleteIssue(tx execer, repoID, id string) error {
	for _, q := range []string{
		`DELETE FROM issues WHERE repo_id=? AND id=?`,
		`DELETE FROM issue_labels WHERE repo_id=? AND issue_id=?`,
		`DELETE FROM issue_assignees WHERE repo_id=? AND issue_id=?`,
		`DELETE FROM comments WHERE repo_id=? AND kind='issue' AND parent=?`,
	} {
		if _, err := tx.Exec(q, repoID, id); err != nil {
			return err
		}
	}
	return deleteDocuments(tx, repoID, KindIssue, id)
}

func insertNumber(tx execer, repoID string, number int, kind, id string) error {
	_, err := tx.Exec(
		`INSERT INTO entity_numbers(repo_id, number, kind, id) VALUES(?,?,?,?)`,
		repoID, number, kind, id)
	return err
}

// addNumbers appends the entities a commit range created, continuing the
// existing sequence. An id the index already knows keeps its number; this is
// what makes a deleted-then-re-added entity cheap and stable.
func addNumbers(tx *sql.Tx, repoID string, additions []metadata.Entity) error {
	rows, err := tx.Query(`SELECT id, number FROM entity_numbers WHERE repo_id=?`, repoID)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	next := 0
	for rows.Next() {
		var id string
		var number int
		if err := rows.Scan(&id, &number); err != nil {
			rows.Close()
			return err
		}
		seen[id] = true
		if number > next {
			next = number
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, e := range additions {
		if seen[e.ID] {
			continue
		}
		next++
		if err := insertNumber(tx, repoID, next, e.Kind, e.ID); err != nil {
			return err
		}
		seen[e.ID] = true
	}
	return nil
}

// unixTime turns a stored epoch second back into a time. Zero stays the zero
// time so a row the index has not filled in reads as absent rather than 1970.
func unixTime(sec int64) time.Time {
	if sec == 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}

// Filter narrows an issue list. Empty fields are ignored.
type Filter struct {
	State    string
	Label    string
	Assignee string
	Query    string
	// Limit caps the rows when it is positive. The overview asks for what fits in
	// its sidebar instead of sorting a repository's whole open queue.
	Limit int
}

// issueTouchTimes maps the paths one `git log` touched to the issues they belong
// to, keeping the newest commit time per issue. rev may be a commit range, so an
// incremental refresh only reads the commits it has not applied.
func issueTouchTimes(g *git.Repo, rev string) (map[string]int64, error) {
	touched, err := g.TouchTimes(rev, metadata.IssuesDir)
	if err != nil {
		return nil, err
	}
	times := make(map[string]int64, len(touched))
	for path, when := range touched {
		id, ok := metadata.IssueIDFromPath(path)
		if !ok {
			if info, attached := metadata.ParseIssueAttachmentPath(path); attached {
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

// issueSelect is the row every issue list scans: the indexed issue with its
// `#42` alias from the numbering table.
const issueSelect = `SELECT i.id, i.title, i.state, i.author, i.created, i.updated, i.labels, i.assignees, i.comments,
	             COALESCE(n.number, 0)
	      FROM issues i
	      LEFT JOIN entity_numbers n ON n.repo_id = i.repo_id AND n.id = i.id`

// Issues returns a repo's indexed issues, most recently updated first. That is
// the order every list shows by default: an issue queue is read for what moved,
// not for what was filed last.
func (s *Store) Issues(repoID string, f Filter) ([]IssueRow, error) {
	q := issueSelect + `
	      WHERE i.repo_id=?`
	args := []any{repoID}
	if f.State != "" && f.State != "all" {
		q += ` AND i.state=?`
		args = append(args, f.State)
	}
	if f.Label != "" {
		q += ` AND i.id IN (SELECT issue_id FROM issue_labels WHERE repo_id=? AND label=?)`
		args = append(args, repoID, f.Label)
	}
	if f.Assignee != "" {
		q += ` AND i.id IN (SELECT issue_id FROM issue_assignees WHERE repo_id=? AND assignee=?)`
		args = append(args, repoID, f.Assignee)
	}
	if term := strings.TrimSpace(f.Query); term != "" {
		q += ` AND (i.title LIKE ? OR i.body LIKE ?)`
		like := "%" + term + "%"
		args = append(args, like, like)
	}
	q += ` ORDER BY i.updated DESC, i.id DESC`
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanIssueRows(rows)
}

// SearchIssues finds the issues a link picker should offer. A term matches a
// title as a substring, and a number or ULID as a typed reference: `42` and
// `#42` find issue 42, and a ULID or its prefix matches from the start. Exact
// references sort ahead of title matches so the issue someone named is first.
func (s *Store) SearchIssues(repoID, term string, limit int) ([]IssueRow, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 8
	}
	ref := strings.TrimPrefix(term, "#")
	number := 0
	if n, err := strconv.Atoi(ref); err == nil && n > 0 {
		number = n
	}
	q := issueSelect + `
	      WHERE i.repo_id=? AND (i.title LIKE ? OR i.id LIKE ?`
	args := []any{repoID, "%" + term + "%", ref + "%"}
	if number > 0 {
		q += ` OR n.number=?`
		args = append(args, number)
	}
	q += `)
	      ORDER BY CASE
	        WHEN i.id=? THEN 0
	        WHEN n.number=? THEN 1
	        WHEN i.id LIKE ? THEN 2
	        ELSE 3 END, i.id DESC
	      LIMIT ?`
	args = append(args, ref, number, ref+"%", limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanIssueRows(rows)
}

func scanIssueRows(rows *sql.Rows) ([]IssueRow, error) {
	var out []IssueRow
	for rows.Next() {
		var r IssueRow
		var created, updated int64
		var labels, assignees string
		if err := rows.Scan(&r.ID, &r.Title, &r.State, &r.Author, &created, &updated, &labels, &assignees, &r.Comments, &r.Number); err != nil {
			return nil, err
		}
		r.Created = unixTime(created)
		r.Updated = unixTime(updated)
		if labels != "" {
			r.Labels = strings.Split(labels, "\x1f")
		}
		if assignees != "" {
			r.Assignees = strings.Split(assignees, "\x1f")
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LoadIssue reads one issue straight from git, so the rendered body and comments
// are always the committed ones. Only that issue's files are read.
func LoadIssue(m *repo.Meta, id string) (*metadata.Issue, error) {
	iss, found, err := metadata.LoadIssueAt(m.Git(), metadata.Ref, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return iss, nil
}

var ErrNotFound = errNotFound{}

type errNotFound struct{}

func (errNotFound) Error() string { return "not found" }

// Labels returns the labels in use for a repo, for the filter UI.
func (s *Store) Labels(repoID string) ([]string, error) {
	rows, err := s.db.Query(
		`SELECT DISTINCT label FROM issue_labels WHERE repo_id=? ORDER BY label`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// Assignees returns the assignees in use for a repo, for the filter UI.
func (s *Store) Assignees(repoID string) ([]string, error) {
	rows, err := s.db.Query(
		`SELECT DISTINCT assignee FROM issue_assignees WHERE repo_id=? ORDER BY assignee`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// IssueCount returns the number of issues in a state. An empty state, or "all",
// counts every issue. It is used by the repository header, which has to answer
// without loading the rows it is counting.
func (s *Store) IssueCount(repoID, state string) (int, error) {
	q := `SELECT COUNT(*) FROM issues WHERE repo_id=?`
	args := []any{repoID}
	if state != "" && state != "all" {
		q += ` AND state=?`
		args = append(args, state)
	}
	var n int
	err := s.db.QueryRow(q, args...).Scan(&n)
	return n, err
}
