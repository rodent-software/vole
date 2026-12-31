package index

// The activity feed, materialised.
//
// The feed is a stream of events: an issue opened, a comment, an approval, a
// closed or merged change, a release. The old page assembled those from the
// source rows on every request and sorted them, so a page cost the repository's
// whole history. Here they are rows with their own time and id, indexed by
// (repository, time), so a page is an index range read and an unfiltered total
// is a stored count.
//
// The row carries the title and assignees the feed shows rather than joining the
// entity at read time: the feed has always shown the current title, and the
// entity's events are replaced when the entity changes. URLs are built from ids
// and the repository name at render time, so a rename cannot leave a dead link.

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// EventRow is one feed event. The renderer turns it into a row: the ids are what
// a URL is made of, and the state is what turns a state event into "closed" or
// "reopened".
type EventRow struct {
	RepoID    string
	ID        string
	Kind      string // issue | change | release
	Type      string // open | comment | approval | state | release
	At        int64
	Actor     string
	Title     string
	Assignees string // \x1f-joined, issue events only
	EntityID  string
	ParentID  string
	CommentID string
	State     string
}

// insertEvent writes one row.
func insertEvent(tx execer, repoID string, e EventRow) error {
	_, err := tx.Exec(
		`INSERT INTO events(repo_id, id, kind, type, at, actor, title, assignees,
		                    entity_id, parent_id, comment_id, state)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		repoID, e.ID, e.Kind, e.Type, e.At, e.Actor, e.Title, e.Assignees,
		e.EntityID, e.ParentID, e.CommentID, e.State)
	return err
}

// deleteEventsForEntity removes an entity's events and reports how many rows
// went, so the repository's stored count can be adjusted by the same amount.
func deleteEventsForEntity(tx execer, repoID, kind, id string) (int, error) {
	res, err := tx.Exec(`DELETE FROM events WHERE repo_id=? AND kind=? AND entity_id=?`, repoID, kind, id)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// insertIssueEvents replaces one issue's events: the opening, every comment, and
// every state change the branch recorded. Deleted comments keep their tombstone
// event, as the feed has always shown that something was said.
func insertIssueEvents(tx *sql.Tx, repoID string, iss *metadata.Issue) (inserted, deleted int, err error) {
	deleted, err = deleteEventsForEntity(tx, repoID, "issue", iss.ID)
	if err != nil {
		return 0, deleted, err
	}
	assignees := strings.Join(iss.Assignees, "\x1f")
	base := EventRow{
		Kind: "issue", At: iss.Created.Unix(), Actor: iss.Author,
		Title: iss.Title, Assignees: assignees, EntityID: iss.ID,
	}
	open := base
	open.ID = "issue:" + iss.ID + ":open"
	open.Type = "open"
	if err := insertEvent(tx, repoID, open); err != nil {
		return 0, deleted, err
	}
	inserted++
	for _, c := range iss.Comments {
		ev := base
		ev.ID = "issue:" + iss.ID + ":comment:" + c.ID
		ev.Type = "comment"
		ev.At = c.Created.Unix()
		ev.Actor = c.Author
		ev.ParentID = iss.ID
		ev.CommentID = c.ID
		if err := insertEvent(tx, repoID, ev); err != nil {
			return inserted, deleted, err
		}
		inserted++
	}
	states, err := entityStateEvents(tx, repoID, "issue", iss.ID)
	if err != nil {
		return inserted, deleted, err
	}
	for _, ev := range states {
		ev.Kind = "issue"
		ev.Title = iss.Title
		ev.Assignees = assignees
		if err := insertEvent(tx, repoID, ev); err != nil {
			return inserted, deleted, err
		}
		inserted++
	}
	return inserted, deleted, nil
}

// insertRequestEvents is the same for a change: opening, comments, approvals and
// state changes.
func insertRequestEvents(tx *sql.Tx, repoID string, req *metadata.Request) (inserted, deleted int, err error) {
	deleted, err = deleteEventsForEntity(tx, repoID, "change", req.ID)
	if err != nil {
		return 0, deleted, err
	}
	base := EventRow{
		Kind: "change", At: req.Created.Unix(), Actor: req.Author,
		Title: req.Title, EntityID: req.ID,
	}
	open := base
	open.ID = "request:" + req.ID + ":open"
	open.Type = "open"
	if err := insertEvent(tx, repoID, open); err != nil {
		return 0, deleted, err
	}
	inserted++
	for _, c := range append(append([]metadata.Comment(nil), req.Comments...), req.AllReviewComments()...) {
		ev := base
		ev.ID = "request:" + req.ID + ":comment:" + c.ID
		ev.Type = "comment"
		ev.At = c.Created.Unix()
		ev.Actor = c.Author
		ev.ParentID = req.ID
		ev.CommentID = c.ID
		if err := insertEvent(tx, repoID, ev); err != nil {
			return inserted, deleted, err
		}
		inserted++
	}
	for _, a := range req.Approvals {
		ev := base
		ev.ID = "request:" + req.ID + ":approval:" + a.Principal
		ev.Type = "approval"
		ev.At = a.Created.Unix()
		ev.Actor = a.Principal
		if err := insertEvent(tx, repoID, ev); err != nil {
			return inserted, deleted, err
		}
		inserted++
	}
	states, err := entityStateEvents(tx, repoID, "request", req.ID)
	if err != nil {
		return inserted, deleted, err
	}
	for _, ev := range states {
		ev.Kind = "change"
		ev.Title = req.Title
		if err := insertEvent(tx, repoID, ev); err != nil {
			return inserted, deleted, err
		}
		inserted++
	}
	return inserted, deleted, nil
}

// entityStateEvents reads the state changes for one entity. The ordinal is part
// of the event id so two changes in the same second keep the branch's order.
func entityStateEvents(tx *sql.Tx, repoID, kind, id string) ([]EventRow, error) {
	rows, err := tx.Query(
		`SELECT sha, state, actor, at, ordinal FROM state_changes
		 WHERE repo_id=? AND kind=? AND id=? ORDER BY ordinal`, repoID, kind, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventRow
	for rows.Next() {
		var (
			sha, state, actor string
			at                int64
			ordinal           int
		)
		if err := rows.Scan(&sha, &state, &actor, &at, &ordinal); err != nil {
			return nil, err
		}
		prefix := "issue"
		if kind == "request" {
			prefix = "request"
		}
		out = append(out, EventRow{
			ID: fmt.Sprintf("%s:%s:state:%08d", prefix, id, ordinal), Type: "state",
			At: at, Actor: actor, EntityID: id, State: state,
		})
	}
	return out, rows.Err()
}

// replaceReleaseEvents replaces a repository's release events with the tags that
// exist now.
func replaceReleaseEvents(tx *sql.Tx, repoID string, tags []git.Tag) (inserted, deleted int, err error) {
	res, err := tx.Exec(`DELETE FROM events WHERE repo_id=? AND kind='release'`, repoID)
	if err != nil {
		return 0, 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, 0, err
	}
	deleted = int(n)
	for _, t := range tags {
		ev := EventRow{
			ID: "release:" + t.Name, Kind: "release", Type: "release",
			At: t.When, Actor: t.Tagger, Title: t.Name, EntityID: t.Name,
		}
		if err := insertEvent(tx, repoID, ev); err != nil {
			return inserted, deleted, err
		}
		inserted++
	}
	return inserted, deleted, nil
}

// bumpEventCount keeps the stored total in step with the rows a refresh added or
// removed.
func bumpEventCount(tx execer, repoID string, delta int) error {
	if delta == 0 {
		return nil
	}
	_, err := tx.Exec(`UPDATE repos SET events_count = MAX(0, events_count + ?) WHERE id=?`, delta, repoID)
	return err
}

// RefreshTags replaces a repository's release events from its tags. It is called
// after any push (post-receive) and after a release written in the browser,
// because a tag is a ref and no metadata write announces it.
func (s *Store) RefreshTags(m *repo.Meta) error {
	tags, err := m.Git().Tags()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	inserted, deleted, err := replaceReleaseEvents(tx, m.ID, tags)
	if err != nil {
		return err
	}
	if err := replaceTagRows(tx, m.ID, tags); err != nil {
		return err
	}
	if err := bumpEventCount(tx, m.ID, inserted-deleted); err != nil {
		return err
	}
	return tx.Commit()
}

// replaceTagRows stores the tag list the releases sections read. A tag is a ref,
// so this is not a metadata commit either: every push refreshes it alongside the
// release events, and a rebuild does the same.
func replaceTagRows(tx execer, repoID string, tags []git.Tag) error {
	if _, err := tx.Exec(`DELETE FROM repo_tags WHERE repo_id=?`, repoID); err != nil {
		return err
	}
	for _, t := range tags {
		annotated := 0
		if t.Annotated {
			annotated = 1
		}
		if _, err := tx.Exec(
			`INSERT INTO repo_tags(repo_id, name, oid, commit_sha, annotated, tagger, when_at, subject)
			 VALUES(?,?,?,?,?,?,?,?)`,
			repoID, t.Name, t.OID, t.Commit, annotated, t.Tagger, t.When, t.Subject); err != nil {
			return err
		}
	}
	return nil
}

// eventQuery is the set of narrowings the feed, a profile and the directory
// share. kind is the event kind (issue, change, release); typ is what happened
// (open, comment, approval, state, release). Either may be empty.
type eventQuery struct {
	kind     string
	typ      string
	actor    string
	assignee string
	// notKind excludes one kind. A profile uses it to leave releases out: a
	// release event names the tag's tagger, which is a Git identity and not the
	// credential that proves an account, so it is not somebody's work here.
	notKind string
}

// where is the WHERE clause the count and the page share.
func (q eventQuery) where(repoIDs []string) (string, []any) {
	conds := []string{`repo_id IN (` + questionMarks(len(repoIDs)) + `)`}
	args := make([]any, 0, len(repoIDs)+3)
	for _, id := range repoIDs {
		args = append(args, id)
	}
	if q.kind != "" {
		conds = append(conds, `kind = ?`)
		args = append(args, q.kind)
	}
	if q.typ != "" {
		conds = append(conds, `type = ?`)
		args = append(args, q.typ)
	}
	if q.notKind != "" {
		conds = append(conds, `kind != ?`)
		args = append(args, q.notKind)
	}
	if q.actor != "" {
		conds = append(conds, `actor = ?`)
		args = append(args, q.actor)
	}
	if q.assignee != "" {
		// Only issue events carry assignees. The column is a \x1f-joined list;
		// char(31) keeps the delimiter out of the query text.
		conds = append(conds,
			`kind = 'issue'`,
			`instr(char(31)||assignees||char(31), char(31)||?||char(31)) > 0`)
		args = append(args, q.assignee)
	}
	return strings.Join(conds, " AND "), args
}

// unfiltered reports whether the query is the whole feed, which is the one case
// a stored per-repository count can answer.
func (q eventQuery) unfiltered() bool {
	return q.kind == "" && q.typ == "" && q.actor == "" && q.assignee == "" && q.notKind == ""
}

// EventCount is how many events the filters select. The unfiltered total is the
// stored per-repository count, so a pager does not count a large repository's
// history on every page; a filtered total is an index scan without the sort.
func (s *Store) EventCount(repoIDs []string, kind, actor, assignee string) (int, error) {
	return s.countEvents(repoIDs, eventQuery{kind: kind, actor: actor, assignee: assignee})
}

func (s *Store) countEvents(repoIDs []string, q eventQuery) (int, error) {
	if len(repoIDs) == 0 {
		return 0, nil
	}
	if q.unfiltered() {
		args := make([]any, 0, len(repoIDs))
		for _, id := range repoIDs {
			args = append(args, id)
		}
		var n int
		err := s.db.QueryRow(
			`SELECT COALESCE(SUM(events_count),0) FROM repos WHERE id IN (`+questionMarks(len(repoIDs))+`)`,
			args...).Scan(&n)
		return n, err
	}
	where, args := q.where(repoIDs)
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM events WHERE `+where, args...).Scan(&n)
	return n, err
}

// eventColumns is the row shape every event query returns.
const eventColumns = `repo_id, id, kind, type, at, actor, title, assignees,
	                  entity_id, parent_id, comment_id, state`

// eventPageQuery builds the query for one page.
//
// The index narrows first. One repository is a range of the (repository, time)
// index; one account is a range of the actor index, which is what makes a profile
// a read of that person's rows rather than a scan of everything they can see; a
// whole-instance feed walks the global time index. In every case the page stops
// after offset+limit matches, so no query sorts a repository's history.
func eventPageQuery(repoIDs []string, q eventQuery, limit, offset int) (string, []any) {
	where, args := q.where(repoIDs)
	args = append(args, limit, offset)
	switch {
	case len(repoIDs) == 1 && q.actor == "":
		return `SELECT ` + eventColumns + ` FROM events WHERE ` + where +
			` ORDER BY at DESC, id DESC LIMIT ? OFFSET ?`, args
	case q.actor != "":
		return `SELECT ` + eventColumns + ` FROM events INDEXED BY events_actor WHERE ` + where +
			` ORDER BY at DESC, id DESC LIMIT ? OFFSET ?`, args
	}
	return `SELECT ` + eventColumns + ` FROM events INDEXED BY events_time WHERE ` + where +
		` ORDER BY at DESC, id DESC LIMIT ? OFFSET ?`, args
}

// Events reads one page of the feed, newest first.
func (s *Store) Events(repoIDs []string, kind, actor, assignee string, limit, offset int) ([]EventRow, error) {
	return s.eventPage(repoIDs, eventQuery{kind: kind, actor: actor, assignee: assignee}, limit, offset)
}

// ActorEvents reads one page of one account's events, optionally narrowed to a
// kind and a type. A profile asks for "alice's reviews" by naming the approval
// type; the repositories are the ones the viewer can read, so the page never
// counts a repository they cannot open. Releases are left out: see eventQuery.
func (s *Store) ActorEvents(repoIDs []string, kind, typ, actor string, limit, offset int) ([]EventRow, error) {
	return s.eventPage(repoIDs, eventQuery{kind: kind, typ: typ, actor: actor, notKind: "release"}, limit, offset)
}

// ActorEventCount is the total ActorEvents pages through.
func (s *Store) ActorEventCount(repoIDs []string, kind, typ, actor string) (int, error) {
	return s.countEvents(repoIDs, eventQuery{kind: kind, typ: typ, actor: actor, notKind: "release"})
}

func (s *Store) eventPage(repoIDs []string, q eventQuery, limit, offset int) ([]EventRow, error) {
	if len(repoIDs) == 0 || limit <= 0 {
		return nil, nil
	}
	query, args := eventPageQuery(repoIDs, q, limit, offset)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventRow
	for rows.Next() {
		var r EventRow
		if err := rows.Scan(&r.RepoID, &r.ID, &r.Kind, &r.Type, &r.At, &r.Actor,
			&r.Title, &r.Assignees, &r.EntityID, &r.ParentID, &r.CommentID, &r.State); err != nil {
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

// LastEventTimes returns the newest event time per repository. It is the card's
// "updated" time, read for a whole page of cards in one grouped query rather
// than one query per card.
func (s *Store) LastEventTimes(repoIDs []string) (map[string]time.Time, error) {
	if len(repoIDs) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(repoIDs))
	for _, id := range repoIDs {
		args = append(args, id)
	}
	rows, err := s.db.Query(
		`SELECT repo_id, MAX(at) FROM events WHERE repo_id IN (`+questionMarks(len(repoIDs))+`)
		 GROUP BY repo_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = time.Unix(at, 0).UTC()
	}
	return out, rows.Err()
}

// LastReleases returns the newest release event's tag name per repository, for a
// card's release chip. It reads the same rows the feed does rather than listing
// tags from git again.
func (s *Store) LastReleases(repoIDs []string) (map[string]string, error) {
	if len(repoIDs) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(repoIDs))
	for _, id := range repoIDs {
		args = append(args, id)
	}
	rows, err := s.db.Query(
		`SELECT repo_id, title FROM events
		 WHERE kind='release' AND repo_id IN (`+questionMarks(len(repoIDs))+`)
		 ORDER BY at DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var repoID, name string
		if err := rows.Scan(&repoID, &name); err != nil {
			return nil, err
		}
		if _, ok := out[repoID]; !ok {
			out[repoID] = name
		}
	}
	return out, rows.Err()
}
