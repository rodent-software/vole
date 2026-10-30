package index

import (
	"database/sql"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

// Ensure refreshes everything a repo derives from its metadata branch: the issue
// rows, the label and assignee filters, and the `#42` numbering. Called on read,
// so a push is visible without a hook or a full rebuild.
//
// A branch that moved forward is refreshed from the paths that changed. The full
// read is reserved for the cases that need it: the first read, a rewritten
// branch, or an incremental refresh that cannot be trusted.
func (s *Store) Ensure(m *repo.Meta) error {
	current, err := m.Git().RevParse(metadata.Ref)
	if err != nil {
		return err
	}
	return s.EnsureAt(m, current)
}

// EnsureAt refreshes the derived rows to the metadata commit the caller already
// resolved. It is Ensure for a caller that needs the commit for something else
// too, so one page does not resolve the same ref twice.
func (s *Store) EnsureAt(m *repo.Meta, current string) error {
	var stored string
	err := s.db.QueryRow(`SELECT issues_sha FROM repos WHERE id=?`, m.ID).Scan(&stored)
	if err != nil {
		return err
	}
	if stored == current {
		return nil
	}
	if stored != "" && current != "" {
		if ok, err := m.Git().IsAncestor(stored, current); err == nil && ok {
			if err := s.indexIssuesFrom(m, stored, current); err == nil {
				return nil
			}
			// The delta could not be applied, so the rows and the stored sha would
			// disagree. Fall through to the reconstruction that defines the index.
		}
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
	for _, table := range []string{"issues", "issue_labels", "issue_assignees", "entity_numbers"} {
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE repo_id=?`, m.ID); err != nil {
			return err
		}
	}
	for number := 1; number <= numbers.Len(); number++ {
		id, kind, ok := numbers.At(number)
		if !ok {
			continue
		}
		if err := insertNumber(tx, m.ID, number, kind, id); err != nil {
			return err
		}
	}
	for _, iss := range list {
		if err := insertIssue(tx, m.ID, iss); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE repos SET issues_sha=? WHERE id=?`, sha, m.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// indexIssuesFrom applies the difference between two commits to the index. The
// caller has already established that from is an ancestor of to, so every issue
// that exists at to is either unchanged, changed in the range, or new.
func (s *Store) indexIssuesFrom(m *repo.Meta, from, to string) error {
	changes, err := m.Git().DiffStatusPaths(from, to, metadata.IssuesDir)
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	for path := range changes {
		if id, ok := metadata.IssueIDFromPath(path); ok {
			ids[id] = true
		}
	}

	// Read every changed issue before opening the write transaction. `to` is a
	// commit, so a concurrent push cannot make the rows describe two different
	// tree states.
	issues := make(map[string]*metadata.Issue, len(ids))
	for id := range ids {
		iss, found, err := metadata.LoadIssueAt(m.Git(), to, id)
		if err != nil {
			return err
		}
		if found {
			issues[id] = iss
		}
	}

	// Numbers are historical: a deleted entity keeps its number, and a creation
	// that was deleted again inside the range still consumed one. The additions
	// are therefore taken from the commit range, not from the current tree.
	groups, err := m.Git().AddedPathsPerCommit(from+".."+to, metadata.IssuesDir, metadata.RequestsDir)
	if err != nil {
		return err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id := range ids {
		if _, found := issues[id]; found {
			continue
		}
		if err := deleteIssue(tx, m.ID, id); err != nil {
			return err
		}
	}
	for _, iss := range issues {
		if err := deleteIssue(tx, m.ID, iss.ID); err != nil {
			return err
		}
		if err := insertIssue(tx, m.ID, iss); err != nil {
			return err
		}
	}
	if err := addNumbers(tx, m.ID, metadata.Additions(groups)); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE repos SET issues_sha=? WHERE id=?`, to, m.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// insertIssue writes the row and filter tables for one issue. The caller decides
// whether it is replacing an existing issue, so this stays one shape used by the
// full rebuild and the incremental refresh alike.
func insertIssue(tx execer, repoID string, iss *metadata.Issue) error {
	if _, err := tx.Exec(
		`INSERT INTO issues(repo_id, id, title, state, author, created, labels, assignees, comments, body)
		 VALUES(?,?,?,?,?,?,?,?,?,?)`,
		repoID, iss.ID, iss.Title, iss.State, iss.Author,
		iss.Created.Unix(), strings.Join(iss.Labels, "\x1f"), strings.Join(iss.Assignees, "\x1f"),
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
	return nil
}

// deleteIssue removes one issue's rows without touching its number. A number is
// spent for good once history assigned it.
func deleteIssue(tx execer, repoID, id string) error {
	for _, q := range []string{
		`DELETE FROM issues WHERE repo_id=? AND id=?`,
		`DELETE FROM issue_labels WHERE repo_id=? AND issue_id=?`,
		`DELETE FROM issue_assignees WHERE repo_id=? AND issue_id=?`,
	} {
		if _, err := tx.Exec(q, repoID, id); err != nil {
			return err
		}
	}
	return nil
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

// issueSelect is the row every issue list scans: the indexed issue with its
// `#42` alias from the numbering table.
const issueSelect = `SELECT i.id, i.title, i.state, i.author, i.created, i.labels, i.assignees, i.comments,
	             COALESCE(n.number, 0)
	      FROM issues i
	      LEFT JOIN entity_numbers n ON n.repo_id = i.repo_id AND n.id = i.id`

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
	q += ` ORDER BY i.id DESC`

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
