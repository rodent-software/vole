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
	for _, iss := range list {
		updated := iss.Updated
		if updated.IsZero() {
			updated = iss.Created
		}
		if _, err := tx.Exec(
			`INSERT INTO issues(repo_id, id, title, state, author, created, updated, labels, comments)
			 VALUES(?,?,?,?,?,?,?,?,?)`,
			m.ID, iss.ID, iss.Title, iss.State, iss.Author,
			iss.Created.Unix(), updated.Unix(), strings.Join(iss.Labels, "\x1f"), len(iss.Comments),
		); err != nil {
			return err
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

func (s *Store) Issues(repoID string) ([]IssueRow, error) {
	rows, err := s.db.Query(
		`SELECT id, title, state, author, created, updated, labels, comments
		 FROM issues WHERE repo_id=? ORDER BY id DESC`, repoID)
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

// IssueCount is used by the repo page.
func (s *Store) IssueCount(repoID string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM issues WHERE repo_id=?`, repoID).Scan(&n)
	return n, err
}

var _ = json.Marshal
var _ = gitx.ZeroSHA
