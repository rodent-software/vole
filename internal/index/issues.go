package index

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/issues"
	"github.com/rodent-software/vole/internal/repo"
)

// EnsureIssues refreshes a repo's indexed issues if the issues branch moved.
// Called on read, so a push is visible without a hook or a full rebuild.
func (s *Store) EnsureIssues(m *repo.Meta) error {
	current := ""
	if sha, err := m.Git().RevParse(issues.Ref); err == nil {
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

// IndexIssues replaces a repo's issue rows from the issues branch.
func (s *Store) IndexIssues(m *repo.Meta) error {
	list, err := issues.Load(m.Git(), issues.Ref)
	if err != nil {
		return err
	}
	sha, err := m.Git().RevParse(issues.Ref)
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
	for _, iss := range list {
		updated := iss.Updated
		if updated.IsZero() {
			updated = iss.Created
		}
		if _, err := tx.Exec(
			`INSERT INTO issues(repo_id, id, title, state, author, created, updated, labels, comments, body)
			 VALUES(?,?,?,?,?,?,?,?,?,?)`,
			m.ID, iss.ID, iss.Title, iss.State, iss.Author,
			iss.Created.Unix(), updated.Unix(), strings.Join(iss.Labels, "\x1f"), len(iss.Comments),
			iss.Description,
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
	State string
	Label string
	Query string
}

func (s *Store) Issues(repoID string, f Filter) ([]IssueRow, error) {
	q := `SELECT id, title, state, author, created, updated, labels, comments
	      FROM issues WHERE repo_id=?`
	args := []any{repoID}
	if f.State != "" && f.State != "all" {
		q += ` AND state=?`
		args = append(args, f.State)
	}
	if f.Label != "" {
		q += ` AND id IN (SELECT issue_id FROM issue_labels WHERE repo_id=? AND label=?)`
		args = append(args, repoID, f.Label)
	}
	if term := strings.TrimSpace(f.Query); term != "" {
		q += ` AND (title LIKE ? OR body LIKE ?)`
		like := "%" + term + "%"
		args = append(args, like, like)
	}
	q += ` ORDER BY id DESC`

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IssueRow
	for rows.Next() {
		var r IssueRow
		var created, updated int64
		var labels string
		if err := rows.Scan(&r.ID, &r.Title, &r.State, &r.Author, &created, &updated, &labels, &r.Comments); err != nil {
			return nil, err
		}
		r.Created = unixTime(created)
		r.Updated = unixTime(updated)
		if labels != "" {
			r.Labels = strings.Split(labels, "\x1f")
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LoadIssue reads one issue straight from git, so the rendered body and comments
// are always the committed ones.
func LoadIssue(m *repo.Meta, id string) (*issues.Issue, error) {
	list, err := issues.Load(m.Git(), issues.Ref)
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

// IssueCount is used by the repo page.
func (s *Store) IssueCount(repoID string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM issues WHERE repo_id=?`, repoID).Scan(&n)
	return n, err
}

var _ = json.Marshal
var _ = gitx.ZeroSHA
