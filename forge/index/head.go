package index

// The head summary: a repository's default branch tip, the language it is mostly
// made of, its newest commits, and (in RefreshContributors) its authors.
//
// The landing and overview pages showed these from git on every request, and the
// history and tree walks are the expensive part. They change only when a push
// moves the default branch, so the push records them and a page reads rows.

import (
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/internal/lang"
)

type headSummary struct {
	SHA       string
	Subject   string
	Author    string
	When      int64
	Language  string
	LangClass string
}

// RefreshHead recomputes a repository's default branch summary, its newest
// commits and its language breakdown. It runs when a push lands (post-receive),
// on a rebuild, and after the default branch changes. If the recorded SHA is
// still the branch tip, nothing is written and changed is false: a tag or
// metadata push then costs one rev-parse, not a tree walk.
func (s *Store) RefreshHead(m *repo.Meta) (changed bool, err error) {
	branch := m.DefaultBranch
	if branch == "" {
		// The hook only knows the directory and the id; the branch is the row's.
		_ = s.db.QueryRow(`SELECT default_branch FROM repos WHERE id=?`, m.ID).Scan(&branch)
	}
	if branch == "" {
		branch = m.Git().Symref()
	}
	sha := ""
	if branch != "" {
		if tip, err := m.Git().RevParse("refs/heads/" + branch); err == nil {
			sha = tip
		}
	}
	var stored string
	if err := s.db.QueryRow(`SELECT head_sha FROM repos WHERE id=?`, m.ID).Scan(&stored); err != nil {
		return false, err
	}
	if stored == sha {
		return false, nil
	}

	var h headSummary
	var commits []CommitRow
	var shares []lang.Share
	if sha != "" {
		h.SHA = sha
		if list, err := m.Git().Log(sha, 5); err == nil {
			for i, c := range list {
				if i == 0 {
					h.Subject, h.Author, h.When = c.Subject, c.Author, c.When
				}
				commits = append(commits, CommitRow{SHA: c.SHA, Subject: c.Subject, Author: c.Author, When: c.When})
			}
		}
		if sizes, err := m.Git().LsTreeSizes(sha); err == nil {
			shares = lang.Breakdown(sizes)
			h.Language, h.LangClass = lang.TopSizes(sizes)
		}
	}
	return true, s.writeHead(m.ID, h, shares, commits)
}

// RefreshContributors records the authors of the default branch's history. It
// walks every commit, so it runs once per pushed tip and on a rebuild, never on
// a metadata refresh.
func (s *Store) RefreshContributors(m *repo.Meta) error {
	var sha string
	if err := s.db.QueryRow(`SELECT head_sha FROM repos WHERE id=?`, m.ID).Scan(&sha); err != nil {
		return err
	}
	var list []ContributorRow
	if sha != "" {
		authors, err := m.Git().Contributors(sha)
		if err != nil {
			return err
		}
		for i, c := range authors {
			if i == 8 {
				break
			}
			list = append(list, ContributorRow{Name: c.Name, Commits: c.Commits})
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM repo_contributors WHERE repo_id=?`, m.ID); err != nil {
		return err
	}
	for i, c := range list {
		if _, err := tx.Exec(
			`INSERT INTO repo_contributors(repo_id, pos, name, commits) VALUES(?,?,?,?)`,
			m.ID, i, c.Name, c.Commits); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// writeHead replaces the head row and the summaries that belong to it in one
// transaction, so a reader never sees a new tip with an old tree.
func (s *Store) writeHead(repoID string, h headSummary, shares []lang.Share, commits []CommitRow) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(
		`UPDATE repos SET head_sha=?, head_subject=?, head_author=?, head_when=?, language=?, lang_class=? WHERE id=?`,
		h.SHA, h.Subject, h.Author, h.When, h.Language, h.LangClass, repoID); err != nil {
		return err
	}
	// The old summaries describe the old tip. The authors are refilled by
	// RefreshContributors; clearing them here means a failure there shows a
	// missing section, not yesterday's authors under today's commit.
	for _, table := range []string{"repo_languages", "repo_commits", "repo_contributors"} {
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE repo_id=?`, repoID); err != nil {
			return err
		}
	}
	for _, sh := range shares {
		if _, err := tx.Exec(
			`INSERT INTO repo_languages(repo_id, name, bytes) VALUES(?,?,?)`,
			repoID, sh.Name, sh.Bytes); err != nil {
			return err
		}
	}
	for i, c := range commits {
		if _, err := tx.Exec(
			`INSERT INTO repo_commits(repo_id, pos, sha, subject, author, when_at) VALUES(?,?,?,?,?,?)`,
			repoID, i, c.SHA, c.Subject, c.Author, c.When); err != nil {
			return err
		}
	}
	return tx.Commit()
}
