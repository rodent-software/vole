// Package index holds the derived read model. Everything in it can be thrown
// away and rebuilt from the repos on disk, which is why it is safe for it to be
// the layer that knows about SQL.
package index

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/sqlstore"
)

type Entry struct {
	ID            string
	Name          string
	Description   string
	DefaultBranch string
	Created       time.Time
	ACLSHA        string
	ACLPrincipals int
	ACLDefault    string
	// The default branch's summary, maintained at push time. A repository with no
	// commits has an empty HeadSHA.
	HeadSHA     string
	HeadSubject string
	HeadAuthor  string
	HeadWhen    int64
	Language    string
	LangClass   string
}

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	db, err := sqlstore.Open(path, sqlstore.Options{MaxConns: 4})
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS repos (
  id             TEXT PRIMARY KEY,
  name           TEXT NOT NULL UNIQUE,
  description    TEXT NOT NULL DEFAULT '',
  default_branch TEXT NOT NULL DEFAULT 'main',
  created        INTEGER NOT NULL,
  acl_sha        TEXT NOT NULL DEFAULT '',
  acl_principals INTEGER NOT NULL DEFAULT 0,
  acl_default    TEXT NOT NULL DEFAULT 'none',
  head_sha       TEXT NOT NULL DEFAULT '',
  head_subject   TEXT NOT NULL DEFAULT '',
  head_author    TEXT NOT NULL DEFAULT '',
  head_when      INTEGER NOT NULL DEFAULT 0,
  language       TEXT NOT NULL DEFAULT '',
  lang_class     TEXT NOT NULL DEFAULT ''
);`); err != nil {
		db.Close()
		return nil, err
	}
	// Added after the first release of the index; the table is disposable, so a
	// failed ALTER (already present) is not an error.
	_, _ = db.Exec(`ALTER TABLE repos ADD COLUMN issues_sha TEXT NOT NULL DEFAULT ''`)
	// events_count is the number of feed events a repository has, so an
	// unfiltered pager gets its total without counting the table.
	_, _ = db.Exec(`ALTER TABLE repos ADD COLUMN events_count INTEGER NOT NULL DEFAULT 0`)
	// The head summary is the default branch's tip and the language it is mostly
	// made of, refreshed when a push lands rather than on every page read.
	for _, col := range []string{
		"head_sha TEXT NOT NULL DEFAULT ''",
		"head_subject TEXT NOT NULL DEFAULT ''",
		"head_author TEXT NOT NULL DEFAULT ''",
		"head_when INTEGER NOT NULL DEFAULT 0",
		"language TEXT NOT NULL DEFAULT ''",
		"lang_class TEXT NOT NULL DEFAULT ''",
	} {
		_, _ = db.Exec(`ALTER TABLE repos ADD COLUMN ` + col)
	}
	// The overview's git-derived summaries, recorded at push time. They are
	// keyed by repo id and replaced together with the head they describe.
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS repo_languages (
  repo_id TEXT NOT NULL,
  name    TEXT NOT NULL,
  bytes   INTEGER NOT NULL,
  PRIMARY KEY (repo_id, name)
);
CREATE TABLE IF NOT EXISTS repo_commits (
  repo_id TEXT NOT NULL,
  pos     INTEGER NOT NULL,
  sha     TEXT NOT NULL,
  subject TEXT NOT NULL,
  author  TEXT NOT NULL,
  when_at INTEGER NOT NULL,
  PRIMARY KEY (repo_id, pos)
);
CREATE TABLE IF NOT EXISTS repo_tags (
  repo_id   TEXT NOT NULL,
  name      TEXT NOT NULL,
  oid       TEXT NOT NULL,
  commit_sha TEXT NOT NULL,
  annotated INTEGER NOT NULL,
  tagger    TEXT NOT NULL,
  when_at   INTEGER NOT NULL,
  subject   TEXT NOT NULL,
  PRIMARY KEY (repo_id, name)
);`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS issues (
  repo_id  TEXT NOT NULL,
  id       TEXT NOT NULL,
  title    TEXT NOT NULL,
  state    TEXT NOT NULL,
  author   TEXT NOT NULL,
  created  INTEGER NOT NULL,
  labels   TEXT NOT NULL DEFAULT '',
  comments INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (repo_id, id)
);`); err != nil {
		db.Close()
		return nil, err
	}
	// Body text is indexed so search does not have to touch git per query.
	_, _ = db.Exec(`ALTER TABLE issues ADD COLUMN body TEXT NOT NULL DEFAULT ''`)
	// Assignees are denormalised onto the row the way labels are: the list page
	// shows them without a join, and the filter table below is what queries use.
	_, _ = db.Exec(`ALTER TABLE issues ADD COLUMN assignees TEXT NOT NULL DEFAULT ''`)
	// updated is when the metadata branch last touched the issue: an edit, a
	// comment, or a state change. The branch keeps no such field — the commit
	// carries the time — so the index derives it from `git log` and stores it,
	// which is what lets the list sort by activity without walking history per
	// page. The index is derived: a stale value is repaired by a rebuild.
	_, _ = db.Exec(`ALTER TABLE issues ADD COLUMN updated INTEGER NOT NULL DEFAULT 0`)
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS issue_labels (
  repo_id  TEXT NOT NULL,
  issue_id TEXT NOT NULL,
  label    TEXT NOT NULL,
  PRIMARY KEY (repo_id, issue_id, label)
);
CREATE INDEX IF NOT EXISTS issue_labels_lookup ON issue_labels(repo_id, label);
CREATE TABLE IF NOT EXISTS issue_assignees (
  repo_id  TEXT NOT NULL,
  issue_id TEXT NOT NULL,
  assignee TEXT NOT NULL,
  PRIMARY KEY (repo_id, issue_id, assignee)
);
CREATE INDEX IF NOT EXISTS issue_assignees_lookup ON issue_assignees(repo_id, assignee);`); err != nil {
		db.Close()
		return nil, err
	}
	// entity_numbers is the `#42` alias. It is derived from history
	// (metadata.LoadNumbers), never written back to the metadata branch, and the
	// primary key on the number is what makes a duplicate impossible rather than
	// merely unlikely.
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS entity_numbers (
  repo_id TEXT NOT NULL,
  number  INTEGER NOT NULL,
  kind    TEXT NOT NULL,
  id      TEXT NOT NULL,
  PRIMARY KEY (repo_id, number)
);
CREATE INDEX IF NOT EXISTS entity_numbers_id ON entity_numbers(repo_id, id);

CREATE TABLE IF NOT EXISTS requests (
  repo_id     TEXT NOT NULL,
  id          TEXT NOT NULL,
  title       TEXT NOT NULL,
  state       TEXT NOT NULL,
  author      TEXT NOT NULL,
  created     INTEGER NOT NULL,
  base        TEXT NOT NULL DEFAULT '',
  head        TEXT NOT NULL DEFAULT '',
  head_ref    TEXT NOT NULL DEFAULT '',
  merged_base TEXT NOT NULL DEFAULT '',
  merged_head TEXT NOT NULL DEFAULT '',
  merged_by   TEXT NOT NULL DEFAULT '',
  merged_at   INTEGER NOT NULL DEFAULT 0,
  body        TEXT NOT NULL DEFAULT '',
  comments    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (repo_id, id)
);
-- A push asks whether any open request follows the branch it moved, so that a
-- branch nobody is proposing from costs nothing.
CREATE INDEX IF NOT EXISTS requests_head_ref ON requests(repo_id, head_ref);
CREATE TABLE IF NOT EXISTS request_closes (
  repo_id    TEXT NOT NULL,
  request_id TEXT NOT NULL,
  issue_id   TEXT NOT NULL,
  -- position keeps the order the request's file lists them in, so a rebuilt
  -- row answers with the same list the branch does.
  position   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (repo_id, request_id, issue_id)
);
CREATE INDEX IF NOT EXISTS request_closes_issue ON request_closes(repo_id, issue_id);
CREATE TABLE IF NOT EXISTS request_approvals (
  repo_id    TEXT NOT NULL,
  request_id TEXT NOT NULL,
  principal  TEXT NOT NULL,
  head       TEXT NOT NULL,
  base       TEXT NOT NULL,
  created    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (repo_id, request_id, principal)
);
-- request_threads is the latest resolution record for a review finding. The
-- finding itself stays an immutable comment; only this collaborative state is
-- replaced when it is resolved or reopened.
CREATE TABLE IF NOT EXISTS request_threads (
  repo_id    TEXT NOT NULL,
  request_id TEXT NOT NULL,
  comment_id TEXT NOT NULL,
  state      TEXT NOT NULL,
  actor      TEXT NOT NULL,
  head       TEXT NOT NULL,
  created    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (repo_id, request_id, comment_id)
);

-- comments holds the discussion on both kinds of entity. The entity row carries
-- the count a list shows; these rows are what search reads and what a future
-- thread renderer can page through.
CREATE TABLE IF NOT EXISTS comments (
  repo_id      TEXT NOT NULL,
  kind         TEXT NOT NULL,
  parent       TEXT NOT NULL,
  id           TEXT NOT NULL,
  author       TEXT NOT NULL,
  created      INTEGER NOT NULL,
  body         TEXT NOT NULL DEFAULT '',
  reply_to     TEXT NOT NULL DEFAULT '',
  deleted      INTEGER NOT NULL DEFAULT 0,
  path         TEXT NOT NULL DEFAULT '',
  side         TEXT NOT NULL DEFAULT '',
  line         INTEGER NOT NULL DEFAULT 0,
  blob         TEXT NOT NULL DEFAULT '',
  comment_kind TEXT NOT NULL DEFAULT '',
  severity     TEXT NOT NULL DEFAULT '',
  head         TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (repo_id, kind, parent, id)
);
CREATE INDEX IF NOT EXISTS comments_parent ON comments(repo_id, kind, parent);

-- artifacts are the release pointers: releases/<tag>/<path> on the metadata
-- branch. The size is the pointer's, which is the artifact's real size, so a
-- release page lists its files without reading the branch.
CREATE TABLE IF NOT EXISTS artifacts (
  repo_id TEXT NOT NULL,
  tag     TEXT NOT NULL,
  name    TEXT NOT NULL,
  oid     TEXT NOT NULL,
  size    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (repo_id, tag, name)
);



-- state_changes is the closed/reopened/merged history the activity feed shows.
-- It is derived from the metadata commit subjects, and keyed by the commit so a
-- refresh that sees the same range twice cannot duplicate an event.
CREATE TABLE IF NOT EXISTS state_changes (
  repo_id TEXT NOT NULL,
  sha     TEXT NOT NULL,
  kind    TEXT NOT NULL,
  id      TEXT NOT NULL,
  state   TEXT NOT NULL,
  actor   TEXT NOT NULL,
  at      INTEGER NOT NULL,
  -- ordinal is the order the commits entered the branch. Commit times are
  -- seconds, so two changes in one second need this to keep their order.
  ordinal INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (repo_id, sha)
);
CREATE INDEX IF NOT EXISTS state_changes_recent ON state_changes(repo_id, ordinal DESC);

-- events is the activity feed as rows: one per issue, change and release, and
-- one per comment, approval and state change. It is the read model the feed
-- pages paginate; the row carries the title and assignees the feed shows, and
-- ids rather than URLs so a repository rename cannot leave a dead link.
CREATE TABLE IF NOT EXISTS events (
  repo_id    TEXT NOT NULL,
  id         TEXT NOT NULL,
  kind       TEXT NOT NULL,   -- issue | change | release
  type       TEXT NOT NULL,   -- open | comment | approval | state | release
  at         INTEGER NOT NULL,
  actor      TEXT NOT NULL,
  title      TEXT NOT NULL,
  assignees  TEXT NOT NULL DEFAULT '',
  entity_id  TEXT NOT NULL,
  parent_id  TEXT NOT NULL DEFAULT '',
  comment_id TEXT NOT NULL DEFAULT '',
  state      TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (repo_id, id)
);
-- The feed's query: one repository, newest first. The id breaks a tie inside a
-- second, so a page boundary cannot repeat or skip an event.
CREATE INDEX IF NOT EXISTS events_repo ON events(repo_id, at DESC, id DESC);
-- The instance feed orders across repositories; this index lets SQLite scan in
-- time order and filter by repository rather than sorting every visible event.
CREATE INDEX IF NOT EXISTS events_time ON events(at DESC, id DESC);
CREATE INDEX IF NOT EXISTS events_entity ON events(repo_id, entity_id);
-- A profile reads one account's events across the repositories the viewer can
-- read. Without this the page would scan every repository's history and filter,
-- which is the cost the (repository, time) index exists to avoid.
CREATE INDEX IF NOT EXISTS events_actor ON events(actor, at DESC, id DESC);`); err != nil {
		db.Close()
		return nil, err
	}
	// updated is when the metadata branch last touched the request, derived from
	// the commits that changed its directory. It is the same disposable shape as
	// an issue's: a stale value is repaired by a rebuild.
	_, _ = db.Exec(`ALTER TABLE requests ADD COLUMN updated INTEGER NOT NULL DEFAULT 0`)
	// Comment kind, finding severity and the reviewed head were added after the
	// first release of the index. A failed ALTER means an old file already has the
	// column, which the migration clears rather than renames.
	for _, col := range []string{
		"comment_kind TEXT NOT NULL DEFAULT ''",
		"severity TEXT NOT NULL DEFAULT ''",
		"head TEXT NOT NULL DEFAULT ''",
	} {
		_, _ = db.Exec(`ALTER TABLE comments ADD COLUMN ` + col)
	}
	// search is the universal search surface: one row for every issue, change
	// request and comment, with the text FTS5 tokenizes. The first four columns are
	// UNINDEXED because they identify the result rather than match it; title and
	// body are what a query looks at. FTS5 ships with the pure-Go driver, so a
	// failure here means the table could not be created, not that the module is
	// missing.
	if _, err := db.Exec(`
CREATE VIRTUAL TABLE IF NOT EXISTS search USING fts5(
  repo_id   UNINDEXED,
  kind      UNINDEXED,
  entity_id UNINDEXED,
  parent_id UNINDEXED,
  title,
  body,
  author    UNINDEXED,
  tokenize = 'unicode61 remove_diacritics 2'
);`); err != nil {
		db.Close()
		return nil, fmt.Errorf("index: cannot create the search table: %w", err)
	}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// schemaVersion is the shape the rows in this file were derived from. It is not
// a migration chain: the index is disposable, so a bump drops the derived rows
// and leaves every repo with an empty issues_sha, which makes the next read
// rebuild that repo from git. A stale row is worse than a rebuild, and a rebuild is the
// operation the index already has to survive.
const schemaVersion = 15

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v == schemaVersion {
		return nil
	}
	if _, err := s.db.Exec(`
DELETE FROM issues;
DELETE FROM issue_labels;
DELETE FROM issue_assignees;
DELETE FROM entity_numbers;
DELETE FROM requests;
DELETE FROM request_closes;
DELETE FROM request_approvals;
DELETE FROM comments;
DELETE FROM request_threads;
DELETE FROM artifacts;
DELETE FROM state_changes;
DELETE FROM events;
DELETE FROM repo_languages;
DELETE FROM repo_commits;
DROP TABLE IF EXISTS repo_contributors;
DELETE FROM repo_tags;
DELETE FROM search;
UPDATE repos SET issues_sha = '', events_count = 0,
  head_sha = '', head_subject = '', head_author = '', head_when = 0,
  language = '', lang_class = '';`); err != nil {
		return err
	}
	_, err := s.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion))
	return err
}

// IssueRow is the indexed view of an issue: enough to list and link, not enough
// to render. The detail page reads the issue from git so bodies are never stale.
type IssueRow struct {
	ID        string
	Title     string
	State     string
	Author    string
	Created   time.Time
	Labels    []string
	Assignees []string
	Comments  int
	// Updated is when the metadata branch last touched the issue: the newest
	// commit over its directory, which covers an edit, a comment, a label change,
	// and a close or reopen. It is at least Created, so a freshly filed issue
	// reads as just updated rather than as never touched.
	Updated time.Time
	// Number is the `#42` alias from entity_numbers, or 0 when the branch has not
	// been indexed yet. It is a display alias; ID remains the identity.
	Number int
}

func (s *Store) Close() error { return s.db.Close() }

// Rebuild discards the index and reconstructs it from the repo store. This is
// the operation that proves the index is derived and not authoritative.
func (s *Store) Rebuild(st *repo.Store) (int, error) {
	repos, err := st.List()
	if err != nil {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM repos`); err != nil {
		return 0, err
	}
	// A rebuild is a replacement, not a merge: rows for a repository that no
	// longer exists must not survive it.
	for _, table := range []string{
		"issues", "issue_labels", "issue_assignees", "requests", "request_closes",
		"request_approvals", "request_threads", "comments", "artifacts", "state_changes", "events", "search", "entity_numbers",
		"repo_languages", "repo_commits", "repo_tags",
	} {
		if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
			return 0, err
		}
	}
	for _, m := range repos {
		e, err := entryFor(m)
		if err != nil {
			return 0, err
		}
		if err := insert(tx, e); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	// Derived rows are indexed per repo after the repo rows exist, because every
	// table is keyed by repo id.
	for _, m := range repos {
		if err := s.IndexRepo(m); err != nil {
			return 0, err
		}
	}
	return len(repos), nil
}

// Upsert refreshes one repo without a full rebuild.
func (s *Store) Upsert(m *repo.Meta) error {
	e, err := entryFor(m)
	if err != nil {
		return err
	}
	return insert(s.db, e)
}

func (s *Store) Remove(id string) error {
	// A removed repository must leave no rows behind: every table is keyed by
	// repo id and nothing else would ever delete them.
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{
		"issues", "issue_labels", "issue_assignees", "requests", "request_closes",
		"request_approvals", "request_threads", "comments", "artifacts", "state_changes", "events", "search",
		"entity_numbers", "repo_languages", "repo_commits", "repo_tags",
	} {
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE repo_id=?`, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM repos WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) List() ([]Entry, error) {
	rows, err := s.db.Query(`SELECT id, name, description, default_branch, created, acl_sha, acl_principals, acl_default,
	       head_sha, head_subject, head_author, head_when, language, lang_class
	FROM repos ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		var created int64
		if err := rows.Scan(&e.ID, &e.Name, &e.Description, &e.DefaultBranch, &created, &e.ACLSHA, &e.ACLPrincipals, &e.ACLDefault,
			&e.HeadSHA, &e.HeadSubject, &e.HeadAuthor, &e.HeadWhen, &e.Language, &e.LangClass); err != nil {
			return nil, err
		}
		e.Created = time.Unix(created, 0).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) Get(name string) (*Entry, error) {
	var e Entry
	var created int64
	err := s.db.QueryRow(`SELECT id, name, description, default_branch, created, acl_sha, acl_principals, acl_default,
	       head_sha, head_subject, head_author, head_when, language, lang_class
	FROM repos WHERE name=?`, name).
		Scan(&e.ID, &e.Name, &e.Description, &e.DefaultBranch, &created, &e.ACLSHA, &e.ACLPrincipals, &e.ACLDefault,
			&e.HeadSHA, &e.HeadSubject, &e.HeadAuthor, &e.HeadWhen, &e.Language, &e.LangClass)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errOSNotExist
	}
	if err != nil {
		return nil, err
	}
	e.Created = time.Unix(created, 0).UTC()
	return &e, nil
}

var errOSNotExist = fmt.Errorf("index: repo not found")

func entryFor(m *repo.Meta) (Entry, error) {
	e := Entry{
		ID:            m.ID,
		Name:          m.Name,
		Description:   m.Description,
		DefaultBranch: m.DefaultBranch,
		Created:       m.Created,
	}
	a, err := m.ACL()
	if err != nil {
		return e, err
	}
	e.ACLDefault = a.Default
	e.ACLPrincipals = len(a.Entries)
	// A digest rather than a commit id: the rules live in the instance database now, so
	// the thing worth recording is which version of them this row was built from.
	if raw, err := a.Bytes(); err == nil {
		sum := sha256.Sum256(raw)
		e.ACLSHA = hex.EncodeToString(sum[:])
	}
	return e, nil
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func insert(x execer, e Entry) error {
	_, err := x.Exec(`INSERT INTO repos(id, name, description, default_branch, created, acl_sha, acl_principals, acl_default)
VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
  name=excluded.name, description=excluded.description, default_branch=excluded.default_branch,
  acl_sha=excluded.acl_sha, acl_principals=excluded.acl_principals, acl_default=excluded.acl_default`,
		e.ID, e.Name, e.Description, e.DefaultBranch, e.Created.Unix(), e.ACLSHA, e.ACLPrincipals, e.ACLDefault)
	return err
}
