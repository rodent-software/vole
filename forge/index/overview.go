package index

// The overview's stored summaries: the default branch's recent commits, the
// languages it is mostly made of, its authors, and the repository's tags.
//
// All four change when a ref moves, so they are written then (see RefreshHead,
// RefreshContributors and RefreshTags) and read as rows. A repository page then
// has no reason to walk the tree or the history.

import "github.com/rodent-software/vole/internal/lang"

type CommitRow struct {
	SHA     string
	Subject string
	Author  string
	When    int64
}

type ContributorRow struct {
	Name    string
	Commits int
}

// TagRow is one entry of refs/tags, peeled to the commit it names.
type TagRow struct {
	Name      string
	OID       string
	Commit    string
	Annotated bool
	Tagger    string
	When      int64
	Subject   string
}

// RecentCommits returns the default branch's newest commits, newest first. It is
// the first page of the history, recorded when the tip was pushed.
func (s *Store) RecentCommits(repoID string, n int) ([]CommitRow, error) {
	q := `SELECT sha, subject, author, when_at FROM repo_commits WHERE repo_id=? ORDER BY pos`
	args := []any{repoID}
	if n > 0 {
		q += ` LIMIT ?`
		args = append(args, n)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CommitRow
	for rows.Next() {
		var c CommitRow
		if err := rows.Scan(&c.SHA, &c.Subject, &c.Author, &c.When); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Languages returns the default branch's language groups by size, largest first.
// The rows include "Other", so a percentage has a total to divide by.
func (s *Store) Languages(repoID string) ([]lang.Share, error) {
	rows, err := s.db.Query(`SELECT name, bytes FROM repo_languages WHERE repo_id=? ORDER BY bytes DESC, name`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []lang.Share
	for rows.Next() {
		var sh lang.Share
		if err := rows.Scan(&sh.Name, &sh.Bytes); err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

// Contributors returns the authors of the default branch, most commits first.
func (s *Store) Contributors(repoID string, n int) ([]ContributorRow, error) {
	q := `SELECT name, commits FROM repo_contributors WHERE repo_id=? ORDER BY pos`
	args := []any{repoID}
	if n > 0 {
		q += ` LIMIT ?`
		args = append(args, n)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ContributorRow
	for rows.Next() {
		var c ContributorRow
		if err := rows.Scan(&c.Name, &c.Commits); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Tags returns the repository's tags, newest first, which is the order the
// releases section shows.
func (s *Store) Tags(repoID string, n int) ([]TagRow, error) {
	q := `SELECT name, oid, commit_sha, annotated, tagger, when_at, subject
	      FROM repo_tags WHERE repo_id=? ORDER BY when_at DESC, name`
	args := []any{repoID}
	if n > 0 {
		q += ` LIMIT ?`
		args = append(args, n)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TagRow
	for rows.Next() {
		var t TagRow
		if err := rows.Scan(&t.Name, &t.OID, &t.Commit, &t.Annotated, &t.Tagger, &t.When, &t.Subject); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
