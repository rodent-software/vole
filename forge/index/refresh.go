package index

// Refreshing the derived rows from the metadata branch.
//
// Ensure runs on read. It resolves the metadata ref, compares it with the commit
// the rows were built from, and applies the difference when the branch moved
// forward. The branch is the source of truth, so everything here can be thrown
// away and rebuilt; the index only has to agree with one commit at a time.

import (
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// Ensure refreshes everything a repo derives from its metadata branch: issues,
// change requests, their comments and sets, the release artifacts, and the `#42`
// numbering. Called on read, so a push is visible without a hook or a full
// rebuild.
//
// A branch that moved forward is refreshed from the paths that changed. The full
// read is reserved for the cases that need it: the first read, a rewritten
// branch, or an incremental refresh that cannot be trusted.
func (s *Store) Ensure(m *repo.Meta) error {
	current, err := m.Git().RefCommit(metadata.Ref)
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
			if err := s.indexFrom(m, stored, current); err == nil {
				return nil
			}
			// The delta could not be applied, so the rows and the stored commit
			// would disagree. Fall through to the reconstruction that defines the
			// index.
		}
	}
	return s.IndexRepo(m)
}

// EnsureIssues keeps the older name used by the issue surfaces and the tests. It
// is Ensure: the refresh covers every table, because they are derived together.
func (s *Store) EnsureIssues(m *repo.Meta) error { return s.Ensure(m) }

// IndexRepo rebuilds every derived row for one repository from the metadata
// branch. It is the definition of the index: the incremental path must produce
// the same rows, and `vole admin index rebuild` is this function for every repo.
func (s *Store) IndexRepo(m *repo.Meta) error {
	g := m.Git()
	commit, err := g.RefCommit(metadata.Ref)
	if err != nil {
		return err
	}
	issues, err := metadata.LoadIssuesAt(g, commit)
	if err != nil {
		return err
	}
	requests, err := metadata.LoadRequestsAt(g, commit)
	if err != nil {
		return err
	}
	numbers, err := metadata.LoadNumbersAt(g, commit)
	if err != nil {
		return err
	}
	artifacts, err := metadata.LoadArtifactsAt(g, commit)
	if err != nil {
		return err
	}
	channels, err := metadata.LoadChannelsAt(g, commit)
	if err != nil {
		return err
	}
	// State changes are the metadata commits' subjects, so a rebuild reads the
	// whole branch and takes every one of them. A repository that never pushed
	// metadata has no branch to read, which is not an error.
	var stateCommits []git.Commit
	if commit != "" {
		if stateCommits, err = g.Log(metadata.Ref, 0); err != nil {
			return err
		}
	}
	tags, err := g.Tags()
	if err != nil {
		return err
	}
	// One `git log` dates every issue's and request's last activity. The branch has
	// no updated field to read, and a process per entity would make a rebuild cost
	// the queue.
	touchTimes, err := issueTouchTimes(g, commit)
	if err != nil {
		return err
	}
	requestTimes, err := requestTouchTimes(g, commit)
	if err != nil {
		return err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := deleteRepoRows(tx, m.ID); err != nil {
		return err
	}
	// State changes come before the entities whose events they produce.
	if err := insertStateChanges(tx, m.ID, stateCommits); err != nil {
		return err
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
	for _, iss := range issues {
		if err := insertIssue(tx, m.ID, iss, touchTimes[iss.ID]); err != nil {
			return err
		}
		if err := replaceComments(tx, m.ID, commentKindIssue, iss.ID, iss.Title, iss.Comments); err != nil {
			return err
		}
		if _, _, err := insertIssueEvents(tx, m.ID, iss); err != nil {
			return err
		}
	}
	for _, req := range requests {
		if err := insertRequest(tx, m.ID, req, requestTimes[req.ID]); err != nil {
			return err
		}
		if err := replaceComments(tx, m.ID, commentKindRequest, req.ID, req.Title, req.Comments); err != nil {
			return err
		}
		if _, _, err := insertRequestEvents(tx, m.ID, req); err != nil {
			return err
		}
	}
	if err := replaceArtifacts(tx, m.ID, artifacts); err != nil {
		return err
	}
	if err := replaceChannels(tx, m.ID, channels); err != nil {
		return err
	}
	if _, _, err := replaceReleaseEvents(tx, m.ID, tags); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE repos SET events_count=(SELECT COUNT(*) FROM events WHERE repo_id=?) WHERE id=?`,
		m.ID, m.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE repos SET issues_sha=? WHERE id=?`, commit, m.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// The metadata rebuild is a good moment to recompute what the overview reads
	// from git: the head and its tree, and the tags. A failure leaves a section
	// empty, not a broken index; the next push or rebuild fills it.
	_, _ = s.RefreshHead(m)
	_ = s.RefreshTags(m)
	return nil
}

// indexFrom applies the difference between two commits to the index. The caller
// has already established that from is an ancestor of to, so every entity that
// exists at to is either unchanged, changed in the range, or new.
func (s *Store) indexFrom(m *repo.Meta, from, to string) error {
	g := m.Git()
	changes, err := g.DiffStatusPaths(from, to,
		metadata.IssuesDir, metadata.ChangesDir, metadata.ReleasesDir, metadata.ChannelsDir)
	if err != nil {
		return err
	}
	// The commits in the range carry the state changes. They also name entities
	// whose events must be rebuilt even when the tree diff has nothing to show: a
	// close followed by a reopen inside the range leaves the file where it
	// started, and an endpoint diff cannot see the two events in between.
	stateCommits, err := g.CommitsBetween(from, to, 0)
	if err != nil {
		return err
	}
	issueIDs := map[string]bool{}
	requestIDs := map[string]bool{}
	for _, c := range stateCommits {
		kind, id, _, ok := metadata.ParseStateSubject(c.Subject)
		if !ok {
			continue
		}
		switch kind {
		case "issue":
			issueIDs[id] = true
		case "request":
			requestIDs[id] = true
		}
	}
	releasesChanged := false
	channelsChanged := false
	for path := range changes {
		switch {
		case strings.HasPrefix(path, metadata.IssuesDir+"/"):
			if id, ok := metadata.IssueIDFromPath(path); ok {
				issueIDs[id] = true
			}
		case strings.HasPrefix(path, metadata.ChangesDir+"/"):
			if id, ok := metadata.RequestIDFromPath(path); ok {
				requestIDs[id] = true
			}
		case strings.HasPrefix(path, metadata.ReleasesDir+"/"):
			releasesChanged = true
		case strings.HasPrefix(path, metadata.ChannelsDir+"/"):
			channelsChanged = true
		}
	}

	// The commits also date each entity's last activity, which is what the lists
	// sort by. They name every issue and request the range touched, including one
	// edited and then edited back: the tree diff cannot see those, but the entity
	// still moved.
	touchTimes, err := issueTouchTimes(g, from+".."+to)
	if err != nil {
		return err
	}
	for id := range touchTimes {
		issueIDs[id] = true
	}
	requestTimes, err := requestTouchTimes(g, from+".."+to)
	if err != nil {
		return err
	}
	for id := range requestTimes {
		requestIDs[id] = true
	}

	// Read every changed entity before opening the write transaction. `to` is a
	// commit, so a concurrent push cannot make the rows describe two tree states.
	issues := make(map[string]*metadata.Issue, len(issueIDs))
	for id := range issueIDs {
		iss, found, err := metadata.LoadIssueAtCommit(g, to, id)
		if err != nil {
			return err
		}
		if found {
			issues[id] = iss
		}
	}
	requests := make(map[string]*metadata.Request, len(requestIDs))
	for id := range requestIDs {
		req, found, err := metadata.LoadRequestAt(g, to, id)
		if err != nil {
			return err
		}
		if found {
			requests[id] = req
		}
	}
	var artifacts map[string][]metadata.Artifact
	if releasesChanged {
		if artifacts, err = metadata.LoadArtifactsAt(g, to); err != nil {
			return err
		}
	}
	var channels []metadata.Channel
	if channelsChanged {
		if channels, err = metadata.LoadChannelsAt(g, to); err != nil {
			return err
		}
	}

	// Numbers are historical: a deleted entity keeps its number, and a creation
	// that was deleted again inside the range still consumed one. The additions
	// are therefore taken from the commit range, not from the current tree.
	groups, err := g.AddedPathsPerCommit(from+".."+to, metadata.IssuesDir, metadata.ChangesDir)
	if err != nil {
		return err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// State changes come first: an entity's events are rebuilt from them.
	if err := insertStateChanges(tx, m.ID, stateCommits); err != nil {
		return err
	}
	eventDelta := 0
	for id := range issueIDs {
		if _, found := issues[id]; found {
			continue
		}
		deleted, err := deleteEventsForEntity(tx, m.ID, "issue", id)
		if err != nil {
			return err
		}
		eventDelta -= deleted
		if err := deleteIssue(tx, m.ID, id); err != nil {
			return err
		}
	}
	for _, iss := range issues {
		if err := deleteIssue(tx, m.ID, iss.ID); err != nil {
			return err
		}
		if err := insertIssue(tx, m.ID, iss, touchTimes[iss.ID]); err != nil {
			return err
		}
		if err := replaceComments(tx, m.ID, commentKindIssue, iss.ID, iss.Title, iss.Comments); err != nil {
			return err
		}
		inserted, deleted, err := insertIssueEvents(tx, m.ID, iss)
		if err != nil {
			return err
		}
		eventDelta += inserted - deleted
	}
	for id := range requestIDs {
		if _, found := requests[id]; found {
			continue
		}
		deleted, err := deleteEventsForEntity(tx, m.ID, "change", id)
		if err != nil {
			return err
		}
		eventDelta -= deleted
		if err := deleteRequest(tx, m.ID, id); err != nil {
			return err
		}
	}
	for _, req := range requests {
		if err := deleteRequest(tx, m.ID, req.ID); err != nil {
			return err
		}
		if err := insertRequest(tx, m.ID, req, requestTimes[req.ID]); err != nil {
			return err
		}
		if err := replaceComments(tx, m.ID, commentKindRequest, req.ID, req.Title, req.Comments); err != nil {
			return err
		}
		inserted, deleted, err := insertRequestEvents(tx, m.ID, req)
		if err != nil {
			return err
		}
		eventDelta += inserted - deleted
	}
	if releasesChanged {
		if err := replaceArtifacts(tx, m.ID, artifacts); err != nil {
			return err
		}
	}
	if channelsChanged {
		if err := replaceChannels(tx, m.ID, channels); err != nil {
			return err
		}
	}
	if err := bumpEventCount(tx, m.ID, eventDelta); err != nil {
		return err
	}
	if err := addNumbers(tx, m.ID, metadata.Additions(groups)); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE repos SET issues_sha=? WHERE id=?`, to, m.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteRepoRows removes every derived row for one repository. It is what makes
// the full rebuild a replacement rather than a merge, and it is why a deleted
// repository cannot leave rows behind.
func deleteRepoRows(tx execer, repoID string) error {
	for _, q := range []string{
		`DELETE FROM issues WHERE repo_id=?`,
		`DELETE FROM issue_labels WHERE repo_id=?`,
		`DELETE FROM issue_assignees WHERE repo_id=?`,
		`DELETE FROM requests WHERE repo_id=?`,
		`DELETE FROM request_closes WHERE repo_id=?`,
		`DELETE FROM request_approvals WHERE repo_id=?`,
		`DELETE FROM comments WHERE repo_id=?`,
		`DELETE FROM artifacts WHERE repo_id=?`,
		`DELETE FROM release_channels WHERE repo_id=?`,
		`DELETE FROM state_changes WHERE repo_id=?`,
		`DELETE FROM events WHERE repo_id=?`,
		`DELETE FROM entity_numbers WHERE repo_id=?`,
	} {
		if _, err := tx.Exec(q, repoID); err != nil {
			return err
		}
	}
	return nil
}
