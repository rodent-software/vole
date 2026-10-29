package index

import (
	"strings"
	"time"

	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

// Ensure refreshes everything a repo derives from its metadata branch: the issue
// rows, the label and assignee filters, and the `#42` numbering. Called on read,
// so a push is visible without a hook or a full rebuild.
func (s *Store) Ensure(m *repo.Meta) error {
	current := ""
	if sha, err := m.Git().RevParse(metadata.Ref); err == nil {
		current = sha
	}
	var stored string
	err := s.db.QueryRow(`SELECT issues_sha FROM repos WHERE id=?`, m.ID).Scan(&stored)
	if err != nil {
		return err
	}
	if stored == current {
		return nil
	}
	return s.IndexIssues(m)
}

// EnsureIssues keeps the older name for the issue surfaces that read it. It is
// Ensure, because numbers live in the same refresh as the issue rows.
func (s *Store) EnsureIssues(m *repo.Meta) error { return s.Ensure(m) }

// IndexIssues replaces a repo's issue rows and its entity numbers from the
// metadata branch.
func (s *Store) IndexIssues(m *repo.Meta) error {
	list, err := metadata.LoadIssues(m.Git(), metadata.Ref)
	if err != nil {
		return err
	}
	numbers, err := metadata.LoadNumbers(m.Git(), metadata.Ref)
	if err != nil {
		return err
	}
	sha, err := m.Git().RevParse(metadata.Ref)
	if err != nil {
		return err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM issues WHERE repo_id=?`, m.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM issue_labels WHERE repo_id=?`, m.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM issue_assignees WHERE repo_id=?`, m.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM entity_numbers WHERE repo_id=?`, m.ID); err != nil {
		return err
	}
	for number := 1; number <= numbers.Len(); number++ {
		id, kind, ok := numbers.At(number)
		if !ok {
			continue
		}
		if _, err := tx.Exec(
			`INSERT INTO entity_numbers(repo_id, number, kind, id) VALUES(?,?,?,?)`,
			m.ID, number, kind, id); err != nil {
			return err
		}
	}
	for _, iss := range list {
		if _, err := tx.Exec(
			`INSERT INTO issues(repo_id, id, title, state, author, created, labels, assignees, comments, body)
			 VALUES(?,?,?,?,?,?,?,?,?,?)`,
			m.ID, iss.ID, iss.Title, iss.State, iss.Author,
			iss.Created.Unix(), strings.Join(iss.Labels, "\x1f"), strings.Join(iss.Assignees, "\x1f"),
			len(iss.Comments), iss.Description,
		); err != nil {
			return err
		}
		for _, l := range iss.Labels {
			if _, err := tx.Exec(
				`INSERT OR IGNORE INTO issue_labels(repo_id, issue_id, label) VALUES(?,?,?)`,
				m.ID, iss.ID, l); err != nil {
				return err
			}
		}
		for _, a := range iss.Assignees {
			if _, err := tx.Exec(
				`INSERT OR IGNORE INTO issue_assignees(repo_id, issue_id, assignee) VALUES(?,?,?)`,
				m.ID, iss.ID, a); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`UPDATE repos SET issues_sha=? WHERE id=?`, sha, m.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// Issues returns a repo's indexed issues, newest first.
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
}

func (s *Store) Issues(repoID string, f Filter) ([]IssueRow, error) {
	q := `SELECT i.id, i.title, i.state, i.author, i.created, i.labels, i.assignees, i.comments,
	             COALESCE(n.number, 0)
	      FROM issues i
	      LEFT JOIN entity_numbers n ON n.repo_id = i.repo_id AND n.id = i.id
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
	q += ` ORDER BY i.id DESC`

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IssueRow
	for rows.Next() {
		var r IssueRow
		var created int64
		var labels, assignees string
		if err := rows.Scan(&r.ID, &r.Title, &r.State, &r.Author, &created, &labels, &assignees, &r.Comments, &r.Number); err != nil {
			return nil, err
		}
		r.Created = unixTime(created)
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
// are always the committed ones.
func LoadIssue(m *repo.Meta, id string) (*metadata.Issue, error) {
	list, err := metadata.LoadIssues(m.Git(), metadata.Ref)
	if err != nil {
		return nil, err
	}
	for _, iss := range list {
		if iss.ID == id {
			return iss, nil
		}
	}
	return nil, ErrNotFound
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
