package server

// Event triggers: change requests, issues, comments, schedules, and manual runs.
//
// A push is a ref, so it can be reconciled from the refs. An event is a change to
// the metadata branch, so it is reconciled from that branch's commits: the cursor is
// the last commit whose events were applied, and every commit after it is read in
// order. That includes writes made by the browser, which never go through a Git
// push, and it keeps the spool a latency optimisation rather than the only path.
//
// A metadata event queues a run at the trusted branch tip (the change request's base,
// or the default branch). A change request's head is described in the payload and
// its changed files are listed there, but the head's code is not checked out: an
// event run must not be a way to execute an unapproved contributor tip.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/core/id"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/landing"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

const (
	metadataTTL    = 5 * time.Second
	maxPayloadBody = 16 << 10
)

// eventPayload is the JSON a triggered step reads from VOLE_EVENT_PATH. It is
// deliberately data: the only place user text reaches a step is this file, not an
// interpolated command.
type eventPayload struct {
	Event           string            `json:"event"`
	Action          string            `json:"action"`
	Repository      string            `json:"repository"`
	Ref             string            `json:"ref,omitempty"`
	Branch          string            `json:"branch,omitempty"`
	Commit          string            `json:"commit,omitempty"`
	Sender          string            `json:"sender,omitempty"`
	BaseSHA         string            `json:"base_sha,omitempty"`
	HeadSHA         string            `json:"head_sha,omitempty"`
	ChangedFiles    []string          `json:"changed_files,omitempty"`
	Conflicts       []string          `json:"conflicts,omitempty"`
	Issue           *payloadIssue     `json:"issue,omitempty"`
	Change          *payloadRequest   `json:"change_request,omitempty"`
	Review          *payloadReview    `json:"review,omitempty"`
	Comment         *payloadComment   `json:"comment,omitempty"`
	CommentOn       string            `json:"comment_on,omitempty"`
	Inputs          map[string]string `json:"inputs,omitempty"`
	Schedule        string            `json:"schedule,omitempty"`
	RunID           string            `json:"run_id,omitempty"`
	Workflow        string            `json:"workflow,omitempty"`
	WorkflowName    string            `json:"workflow_name,omitempty"`
	Job             string            `json:"job,omitempty"`
	RunStatus       string            `json:"run_status,omitempty"`
	RunURL          string            `json:"run_url,omitempty"`
	LogURL          string            `json:"log_url,omitempty"`
	RunAttempt      int               `json:"run_attempt,omitempty"`
	RunExitCode     int               `json:"run_exit_code,omitempty"`
	Failure         string            `json:"failure,omitempty"`
	FailureMessage  string            `json:"failure_message,omitempty"`
	FailedStep      *payloadStep      `json:"failed_step,omitempty"`
	CandidateRef    string            `json:"candidate_ref,omitempty"`
	CandidateCommit string            `json:"candidate_commit,omitempty"`
}

// payloadStep describes the workflow step that decided a failed run, so a
// consumer does not have to open the log just to learn which step failed.
type payloadStep struct {
	Number   int    `json:"number"`
	Name     string `json:"name"`
	ExitCode int    `json:"exit_code"`
}

type payloadIssue struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	State            string   `json:"state"`
	Author           string   `json:"author"`
	Labels           []string `json:"labels,omitempty"`
	Assignees        []string `json:"assignees,omitempty"`
	AssigneesAdded   []string `json:"assignees_added,omitempty"`
	AssigneesRemoved []string `json:"assignees_removed,omitempty"`
	Mentions         []string `json:"mentions,omitempty"`
	Body             string   `json:"body,omitempty"`
	BodyTruncated    bool     `json:"body_truncated,omitempty"`
	URL              string   `json:"url"`
}

type payloadRequest struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	State         string   `json:"state"`
	Author        string   `json:"author"`
	Base          string   `json:"base"`
	Head          string   `json:"head"`
	HeadRef       string   `json:"head_ref,omitempty"`
	Mentions      []string `json:"mentions,omitempty"`
	Body          string   `json:"body,omitempty"`
	BodyTruncated bool     `json:"body_truncated,omitempty"`
	URL           string   `json:"url"`
}

type payloadReview struct {
	ID         string   `json:"id"`
	Author     string   `json:"author"`
	State      string   `json:"state"`
	Head       string   `json:"head"`
	Created    string   `json:"created,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	Truncated  bool     `json:"summary_truncated,omitempty"`
	CommentIDs []string `json:"comment_ids,omitempty"`
	ReplyIDs   []string `json:"reply_ids,omitempty"`
	URL        string   `json:"url"`
}

type payloadComment struct {
	ID            string   `json:"id"`
	Author        string   `json:"author"`
	Kind          string   `json:"kind,omitempty"`
	Body          string   `json:"body,omitempty"`
	BodyTruncated bool     `json:"body_truncated,omitempty"`
	Mentions      []string `json:"mentions,omitempty"`
	ReplyTo       string   `json:"reply_to,omitempty"`
	ReplyToAuthor string   `json:"reply_to_author,omitempty"`
	Deleted       bool     `json:"deleted,omitempty"`
	URL           string   `json:"url"`
}

// watchMetadata applies metadata events at startup and then on a timer. A browser
// write also pokes the wake channel, so a comment does not wait for the tick.
func (s *Server) watchMetadata(ctx context.Context) {
	s.reconcileMetadata(true)
	t := time.NewTicker(metadataTTL)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.reconcileMetadata(false)
		case <-s.metadataWake:
			s.reconcileMetadata(false)
		}
	}
}

func (s *Server) wakeMetadata(repo string) {
	select {
	case s.metadataWake <- struct{}{}:
	default:
	}
}

// reconcileMetadata moves each repository's metadata cursor forward one commit at a
// time. A repository whose metadata branch has not been seen yet is baselined: an
// instance that starts on an old repository must not replay every issue it ever had.
func (s *Server) reconcileMetadata(baseline bool) {
	repos, err := s.Repos.List()
	if err != nil {
		s.Log.Warn("ci: cannot list repositories for metadata events", "err", err)
		return
	}
	now := time.Now().UTC()
	for _, m := range repos {
		tip, err := m.Git().RevParse(metadata.Ref)
		if err != nil || tip == "" {
			continue
		}
		cursors, err := s.Runs.Cursors(m.Name)
		if err != nil {
			s.Log.Warn("ci: cannot read metadata cursor", "repo", m.Name, "err", err)
			continue
		}
		old, seen := cursors[metadata.Ref]
		if !seen {
			if baseline {
				// Start from here rather than firing every event the repository
				// accumulated before this instance first looked. A branch created later
				// has no earlier events to lose.
				if err := s.Runs.SetCursor(m.Name, metadata.Ref, tip, now); err != nil {
					s.Log.Warn("ci: cannot baseline the metadata cursor", "repo", m.Name, "err", err)
				}
				continue
			}
			old = ""
		}
		if old == tip {
			continue
		}
		if old != "" {
			ancestor, err := m.Git().IsAncestor(old, tip)
			if err != nil || !ancestor {
				// A rewritten metadata branch is not a sequence of events to replay.
				if err := s.Runs.SetCursor(m.Name, metadata.Ref, tip, now); err != nil {
					s.Log.Warn("ci: cannot reset the metadata cursor", "repo", m.Name, "err", err)
				}
				continue
			}
		}
		commits, err := m.Git().LogRange(old, tip)
		if err != nil {
			s.Log.Warn("ci: cannot read metadata commits", "repo", m.Name, "err", err)
			continue
		}
		for _, c := range commits {
			s.processMetadataCommit(m, c)
			if err := s.Runs.SetCursor(m.Name, metadata.Ref, c.SHA, now); err != nil {
				s.Log.Warn("ci: cannot record the metadata cursor", "repo", m.Name, "commit", c.SHA, "err", err)
			}
		}
	}
}

// processMetadataRange applies the commits of one metadata push immediately, so a
// CLI comment does not wait for the reconciler's tick. The cursor is left to the
// reconciler: this is an optimisation, and the reconciler is what makes the range
// complete when a spool entry was never written.
func (s *Server) processMetadataRange(repoName, old, next string) {
	if next == "" || next == git.ZeroSHA {
		return
	}
	m, err := s.Repos.Open(repoName)
	if err != nil {
		return
	}
	if old != "" && old != git.ZeroSHA {
		ancestor, err := m.Git().IsAncestor(old, next)
		if err != nil || !ancestor {
			return
		}
	}
	commits, err := m.Git().LogRange(old, next)
	if err != nil {
		s.Log.Warn("ci: cannot read metadata commits from the spool", "repo", repoName, "err", err)
		return
	}
	for _, c := range commits {
		s.processMetadataCommit(m, c)
	}
}

func (s *Server) processMetadataCommit(m *repo.Meta, c git.Commit) {
	if strings.Contains(c.Subject, "[vole-review-migration]") {
		return
	}
	parents, err := m.Git().CommitParents(c.SHA)
	if err != nil {
		s.Log.Warn("ci: cannot read metadata commit parents", "repo", m.Name, "commit", c.SHA, "err", err)
		return
	}
	old := ""
	if len(parents) > 0 {
		old = parents[0]
	}
	changed, err := changedPaths(m.Git(), old, c.SHA)
	if err != nil {
		s.Log.Warn("ci: cannot read metadata changes", "repo", m.Name, "commit", c.SHA, "err", err)
		return
	}
	acl, _ := m.ACL()
	seen := map[string]bool{}
	for _, path := range changed {
		issueID, commentID, kind, ok := metadataPathIDs(path)
		if !ok {
			continue
		}
		where := c.SHA + ":" + kind + ":" + issueID + ":" + commentID
		if seen[where] {
			continue
		}
		seen[where] = true
		s.processMetadataPath(m, old, c, acl, issueID, commentID, kind)
	}
}

// metadataPathIDs names the entity a metadata path belongs to. The paths are the
// public format, so this is the one place the server decides what an issue, a
// request, an approval and a comment look like on disk.
func metadataPathIDs(path string) (entityID, commentID, kind string, ok bool) {
	parts := strings.Split(path, "/")
	switch {
	case len(parts) == 3 && parts[0] == metadata.IssuesDir && parts[2] == "issue.md":
		if id.Valid(parts[1]) {
			return parts[1], "", "issue", true
		}
	case len(parts) == 4 && parts[0] == metadata.IssuesDir && parts[2] == "comments" &&
		strings.HasSuffix(parts[3], ".md"):
		cid := strings.TrimSuffix(parts[3], ".md")
		if id.Valid(parts[1]) && id.Valid(cid) {
			return parts[1], cid, "issue_comment", true
		}
	case len(parts) == 3 && parts[0] == metadata.ChangesDir && parts[2] == "change.md":
		if id.Valid(parts[1]) {
			return parts[1], "", "request", true
		}
	case len(parts) == 4 && parts[0] == metadata.ChangesDir && parts[2] == "comments" &&
		strings.HasSuffix(parts[3], ".md"):
		cid := strings.TrimSuffix(parts[3], ".md")
		if id.Valid(parts[1]) && id.Valid(cid) {
			return parts[1], cid, "request_comment", true
		}
	case len(parts) == 4 && parts[0] == metadata.ChangesDir && parts[2] == "approvals":
		if id.Valid(parts[1]) {
			return parts[1], "", "approval", true
		}
	case len(parts) == 4 && parts[0] == metadata.ChangesDir && parts[2] == "reviews" &&
		strings.HasSuffix(parts[3], ".md"):
		rid := strings.TrimSuffix(parts[3], ".md")
		if id.Valid(parts[1]) && id.Valid(rid) {
			return parts[1], rid, "request_review", true
		}
	}
	return "", "", "", false
}

func (s *Server) processMetadataPath(m *repo.Meta, old string, c git.Commit, acl *access.ACL, entityID, commentID, kind string) {
	switch kind {
	case "issue":
		s.issueEvent(m, old, c, acl, entityID)
	case "issue_comment":
		s.commentEvent(m, old, c, acl, entityID, commentID, false)
	case "request_comment":
		s.commentEvent(m, old, c, acl, entityID, commentID, true)
	case "request_review":
		s.reviewEvent(m, old, c, acl, entityID, commentID)
	case "request", "approval":
		s.changeRequestEvent(m, old, c, acl, entityID, kind == "request")
	}
}

func (s *Server) issueEvent(m *repo.Meta, old string, c git.Commit, acl *access.ACL, issueID string) {
	oldIssue, _, _ := metadata.LoadIssueAtCommit(m.Git(), old, issueID)
	newIssue, exists, err := metadata.LoadIssueAtCommit(m.Git(), c.SHA, issueID)
	if err != nil || !exists {
		return
	}
	var oldAssignees []string
	if oldIssue != nil {
		oldAssignees = oldIssue.Assignees
	}
	added, removed := nameDiff(oldAssignees, newIssue.Assignees)
	actions := make([]string, 0, 2)
	switch {
	case oldIssue == nil:
		actions = append(actions, "opened")
	case oldIssue.State != newIssue.State:
		if newIssue.State == "closed" {
			actions = append(actions, "closed")
		} else {
			actions = append(actions, "reopened")
		}
	default:
		actions = append(actions, "edited")
	}
	// An assignment is also an edit, so an existing edited listener keeps seeing
	// the change. A workflow that wants only assignments listens for assigned.
	if oldIssue != nil && len(added) > 0 {
		actions = append(actions, "assigned")
	}
	ref, branch, commit, err := s.defaultBranchCommit(m)
	if err != nil {
		s.Log.Warn("ci: cannot resolve the default branch for an issue event", "repo", m.Name, "err", err)
		return
	}
	body, clipped := clipBody(newIssue.Description)
	payload := eventPayload{
		Event: "issue", Repository: m.Name, Ref: ref, Branch: branch,
		Commit: commit, Sender: c.Author,
		Issue: &payloadIssue{
			ID: newIssue.ID, Title: newIssue.Title, State: newIssue.State, Author: newIssue.Author,
			Labels: newIssue.Labels, Assignees: newIssue.Assignees,
			AssigneesAdded: added, AssigneesRemoved: removed,
			Mentions: metadata.Mentions(newIssue.Description),
			Body:     body, BodyTruncated: clipped,
			URL: "/" + m.Name + "/issues/" + newIssue.ID,
		},
	}
	s.queueEvent(m, "issue", issueID, ref, branch, "", commit, acl, payload, c.SHA, actions)
}

// nameDiff reports which names were added to and removed from a set. Both lists
// keep the order the metadata writer stores, so the event is deterministic.
func nameDiff(before, after []string) (added, removed []string) {
	had := make(map[string]bool, len(before))
	for _, name := range before {
		had[name] = true
	}
	have := make(map[string]bool, len(after))
	for _, name := range after {
		have[name] = true
		if !had[name] {
			added = append(added, name)
		}
	}
	for _, name := range before {
		if !have[name] {
			removed = append(removed, name)
		}
	}
	return added, removed
}

func (s *Server) commentEvent(m *repo.Meta, old string, c git.Commit, acl *access.ACL, entityID, commentID string, request bool) {
	var server string
	if request {
		server = "request"
	} else {
		server = "issue"
	}
	oldComment := findComment(m, old, entityID, commentID, request)
	newComment := findComment(m, c.SHA, entityID, commentID, request)
	if oldComment == nil && newComment == nil {
		return
	}
	action := "edited"
	switch {
	case oldComment == nil:
		action = "created"
	case newComment == nil || newComment.Deleted && !oldComment.Deleted:
		action = "deleted"
	}
	shown := newComment
	if shown == nil {
		shown = oldComment
	}
	ref, branch, commit, err := s.defaultBranchCommit(m)
	if err != nil {
		s.Log.Warn("ci: cannot resolve the default branch for a comment event", "repo", m.Name, "err", err)
		return
	}
	var issue *payloadIssue
	var change *payloadRequest
	var baseSHA, headSHA string
	var changedFiles []string
	var url string
	if request {
		if req, ok, _ := metadata.LoadRequestAt(m.Git(), c.SHA, entityID); ok && req != nil {
			url = "/" + m.Name + "/changes/" + req.ID
			body, clipped := clipBody(req.Description)
			change = &payloadRequest{ID: req.ID, Title: req.Title, State: req.State, Author: req.Author,
				Base: req.Base, Head: req.Head, HeadRef: req.HeadRef,
				Mentions: metadata.Mentions(req.Description), Body: body,
				BodyTruncated: clipped, URL: url}
			// A comment on a change request is also a review trigger. Carry the
			// same base/head context as a change-request event so a handler can
			// fetch and diff the proposed head without another lookup.
			headSHA = req.Head
			if req.Base != "" {
				baseRef := "refs/heads/" + req.Base
				if base, err := m.Git().RevParse(baseRef); err == nil && base != "" {
					baseSHA = base
					if changed, err := changedPaths(m.Git(), base, req.Head); err == nil {
						changedFiles = changed
					} else {
						s.Log.Warn("ci: cannot read a change's files for a comment event", "repo", m.Name,
							"request", req.ID, "err", err)
					}
				} else {
					s.Log.Warn("ci: cannot resolve a change's base for a comment event", "repo", m.Name,
						"request", req.ID, "base", req.Base, "err", err)
				}
			}
		}
	} else if iss, ok, _ := metadata.LoadIssueAtCommit(m.Git(), c.SHA, entityID); ok && iss != nil {
		url = "/" + m.Name + "/issues/" + iss.ID
		body, clipped := clipBody(iss.Description)
		issue = &payloadIssue{ID: iss.ID, Title: iss.Title, State: iss.State, Author: iss.Author,
			Labels: iss.Labels, Assignees: iss.Assignees, Mentions: metadata.Mentions(iss.Description),
			Body: body, BodyTruncated: clipped, URL: url}
	}
	replyToAuthor := ""
	if shown.ReplyTo != "" {
		parent := findComment(m, c.SHA, entityID, shown.ReplyTo, request)
		if parent == nil {
			parent = findComment(m, old, entityID, shown.ReplyTo, request)
		}
		if parent != nil {
			replyToAuthor = parent.Author
		}
	}
	body, clipped := clipBody(shown.Body)
	payload := eventPayload{
		Event: "comment", Action: action, Repository: m.Name, Ref: ref, Branch: branch,
		Commit: commit, Sender: c.Author, BaseSHA: baseSHA, HeadSHA: headSHA,
		ChangedFiles: changedFiles, CommentOn: server, Issue: issue, Change: change,
		Comment: &payloadComment{ID: shown.ID, Author: shown.Author, Kind: shown.EffectiveKind(), Body: body,
			BodyTruncated: clipped, Mentions: metadata.Mentions(shown.Body),
			ReplyTo: shown.ReplyTo, ReplyToAuthor: replyToAuthor, Deleted: shown.Deleted,
			URL: url + "#c-" + shown.ID},
	}
	// A comment is its own subject, so editing or deleting one supersedes that comment's
	// queued event without touching a reply to another comment.
	s.queueEvent(m, "comment", entityID+":"+commentID, ref, branch, "", commit, acl, payload,
		c.SHA, []string{action})
}

func findComment(m *repo.Meta, commit, entityID, commentID string, request bool) *metadata.Comment {
	if commit == "" {
		return nil
	}
	if request {
		req, ok, _ := metadata.LoadRequestAt(m.Git(), commit, entityID)
		if !ok || req == nil {
			return nil
		}
		for i := range req.Comments {
			if req.Comments[i].ID == commentID {
				return &req.Comments[i]
			}
		}
		return nil
	}
	iss, ok, _ := metadata.LoadIssueAtCommit(m.Git(), commit, entityID)
	if !ok || iss == nil {
		return nil
	}
	for i := range iss.Comments {
		if iss.Comments[i].ID == commentID {
			return &iss.Comments[i]
		}
	}
	return nil
}

func (s *Server) changeRequestEvent(m *repo.Meta, old string, c git.Commit, acl *access.ACL, requestID string, requestFile bool) {
	oldReq, _, _ := metadata.LoadRequestAt(m.Git(), old, requestID)
	newReq, exists, err := metadata.LoadRequestAt(m.Git(), c.SHA, requestID)
	if err != nil || !exists || newReq == nil {
		return
	}
	baseRef := "refs/heads/" + newReq.Base
	base, err := m.Git().RevParse(baseRef)
	if err != nil || base == "" {
		s.Log.Warn("ci: cannot resolve a change's base for an event", "repo", m.Name, "request", requestID, "base", newReq.Base, "err", err)
		return
	}
	changed, err := changedPaths(m.Git(), base, newReq.Head)
	if err != nil {
		s.Log.Warn("ci: cannot read a change's files for an event", "repo", m.Name, "request", requestID, "err", err)
		return
	}
	body, clipped := clipBody(newReq.Description)
	payload := eventPayload{
		Event: "change_request", Repository: m.Name, Ref: baseRef, Branch: newReq.Base,
		Commit: base, Sender: c.Author, BaseSHA: base, HeadSHA: newReq.Head,
		ChangedFiles: changed,
		Change: &payloadRequest{ID: newReq.ID, Title: newReq.Title, State: newReq.State,
			Author: newReq.Author, Base: newReq.Base, Head: newReq.Head, HeadRef: newReq.HeadRef,
			Mentions: metadata.Mentions(newReq.Description),
			Body:     body, BodyTruncated: clipped, URL: "/" + m.Name + "/changes/" + newReq.ID},
	}
	actions := []string{}
	switch {
	case oldReq == nil:
		actions = append(actions, "opened")
	case oldReq.State != newReq.State:
		switch newReq.State {
		case "merged":
			actions = append(actions, "merged")
		case "closed":
			actions = append(actions, "closed")
		case "open":
			actions = append(actions, "updated")
		}
	case requestFile && (oldReq.Head != newReq.Head || oldReq.HeadRef != newReq.HeadRef ||
		oldReq.Base != newReq.Base || oldReq.Title != newReq.Title ||
		oldReq.Description != newReq.Description):
		actions = append(actions, "updated")
	}
	required := 0
	if acl != nil {
		required = acl.RequiredApprovals()
	}
	if newReq.State == "open" && required > 0 && acl != nil {
		nowReady := newReq.CurrentApprovalsBy(acl.EligibleApprover) >= required
		wasReady := oldReq != nil && oldReq.State == "open" &&
			oldReq.CurrentApprovalsBy(acl.EligibleApprover) >= required
		if nowReady && !wasReady {
			actions = append(actions, "ready")
		}
	}
	s.queueEvent(m, "change_request", requestID, baseRef, newReq.Base, "", base, acl, payload,
		c.SHA, actions)
}

func (s *Server) reviewEvent(m *repo.Meta, old string, c git.Commit, acl *access.ACL, requestID, reviewID string) {
	if old != "" {
		if oldReq, _, _ := metadata.LoadRequestAt(m.Git(), old, requestID); oldReq != nil && oldReq.Review(reviewID) != nil {
			return
		}
	}
	newReq, exists, err := metadata.LoadRequestAt(m.Git(), c.SHA, requestID)
	if err != nil || !exists || newReq == nil {
		return
	}
	review := newReq.Review(reviewID)
	if review == nil {
		return
	}
	baseRef := "refs/heads/" + newReq.Base
	base, err := m.Git().RevParse(baseRef)
	if err != nil || base == "" {
		s.Log.Warn("ci: cannot resolve a change's base for a review event", "repo", m.Name, "request", requestID, "base", newReq.Base, "err", err)
		return
	}
	changed, err := changedPaths(m.Git(), base, review.Head)
	if err != nil {
		s.Log.Warn("ci: cannot read a change's files for a review event", "repo", m.Name, "request", requestID, "err", err)
		return
	}
	body, clipped := clipBody(newReq.Description)
	url := "/" + m.Name + "/changes/" + newReq.ID
	summary, summaryClipped := clipBody(review.Body)
	var commentIDs, replyIDs []string
	for _, cm := range review.Comments {
		if cm.ReplyTo == "" {
			commentIDs = append(commentIDs, cm.ID)
		} else {
			replyIDs = append(replyIDs, cm.ID)
		}
	}
	payload := eventPayload{
		Event: "change_request_review", Action: "submitted", Repository: m.Name,
		Ref: baseRef, Branch: newReq.Base, Commit: base, Sender: review.Author,
		BaseSHA: base, HeadSHA: review.Head, ChangedFiles: changed,
		Change: &payloadRequest{ID: newReq.ID, Title: newReq.Title, State: newReq.State,
			Author: newReq.Author, Base: newReq.Base, Head: newReq.Head, HeadRef: newReq.HeadRef,
			Mentions: metadata.Mentions(newReq.Description), Body: body, BodyTruncated: clipped,
			URL: url},
		Review: &payloadReview{ID: review.ID, Author: review.Author, State: review.State,
			Head: review.Head, Created: review.Created.UTC().Format(time.RFC3339),
			Summary: summary, Truncated: summaryClipped,
			CommentIDs: commentIDs, ReplyIDs: replyIDs, URL: url + "#review-" + review.ID},
	}
	s.queueEvent(m, "change_request_review", requestID, baseRef, newReq.Base, "", base, acl, payload,
		c.SHA, []string{"submitted"})
}

func (s *Server) defaultBranchCommit(m *repo.Meta) (ref, branch, commit string, err error) {
	branch = strings.TrimSpace(m.DefaultBranch)
	if branch == "" {
		branch = "main"
	}
	ref = "refs/heads/" + branch
	commit, err = m.Git().RevParse(ref)
	if err != nil {
		return "", "", "", err
	}
	if commit == "" {
		return "", "", "", fmt.Errorf("%s has no commits", ref)
	}
	return ref, branch, commit, nil
}

// queueEvent queues the runs for one repository event. Every action in the batch
// shares the event's subject and sees the whole batch, so the actions of one event do
// not supersede each other while an older event for the same subject is retired.
func (s *Server) queueEvent(m *repo.Meta, trigger, subject, ref, branch, tag, commit string, acl *access.ACL, payload eventPayload, metaCommit string, actions []string) {
	batch := make([]string, len(actions))
	for i, action := range actions {
		batch[i] = metaCommit + ":" + trigger + ":" + action + ":" + subject
	}
	for i, action := range actions {
		s.queuePayload(m, trigger, action, ref, branch, tag, commit, acl, payload, batch[i], subject, batch)
	}
}

// conflictOccurrence is the durable identity of one base/head pair's conflict
// event. A deterministic key lets a restarted server see from the queue that the
// pair was already reported, while moving the base or head produces a new key.
func conflictOccurrence(requestID, baseTip, head string) string {
	return fmt.Sprintf("conflict:%s:%s:%s", requestID, baseTip, head)
}

// queueConflictEvent asks the request author's workflow to resolve a conflict
// between the current base tip and the request head. The event runs on the base
// branch tip (the trusted tree); the payload names the conflicting head and paths.
func (s *Server) queueConflictEvent(m *repo.Meta, acl *access.ACL, req *metadata.Request, baseTip, head string, conflicts []string) {
	baseRef := "refs/heads/" + req.Base
	changed, err := changedPaths(m.Git(), baseTip, head)
	if err != nil {
		s.Log.Warn("ci: cannot read changed paths for a conflict event", "repo", m.Name, "request", req.ID, "err", err)
	}
	body, clipped := clipBody(req.Description)
	payload := eventPayload{
		Event: "change_request", Action: "conflicted", Repository: m.Name, Ref: baseRef,
		Branch: req.Base, Commit: baseTip, Sender: req.Author, BaseSHA: baseTip,
		HeadSHA: head, ChangedFiles: changed, Conflicts: conflicts,
		Change: &payloadRequest{
			ID: req.ID, Title: req.Title, State: req.State, Author: req.Author,
			Base: req.Base, Head: req.Head, HeadRef: req.HeadRef,
			Mentions: metadata.Mentions(req.Description), Body: body, BodyTruncated: clipped,
			URL: "/" + m.Name + "/changes/" + req.ID,
		},
	}
	occurrence := conflictOccurrence(req.ID, baseTip, head)
	s.queuePayload(m, "change_request", "conflicted", baseRef, req.Base, "", baseTip, acl,
		payload, occurrence, req.ID, []string{occurrence})
}

func (s *Server) queuePayload(m *repo.Meta, trigger, action, ref, branch, tag, commit string, acl *access.ACL, payload eventPayload, occurrence, subject string, batch []string) {
	payload.Event = trigger
	payload.Action = action
	body, err := json.Marshal(payload)
	if err != nil {
		s.Log.Warn("ci: cannot build an event payload", "repo", m.Name, "trigger", trigger, "err", err)
		return
	}
	if len(body) > ci.MaxEventPayloadBytes {
		s.Log.Warn("ci: event payload is too large", "repo", m.Name, "trigger", trigger,
			"bytes", len(body), "limit", ci.MaxEventPayloadBytes)
		return
	}
	event := eventContext(trigger, action, payload, acl)
	entity, commentID := subject, ""
	if trigger == "comment" {
		if id, cid, ok := strings.Cut(subject, ":"); ok {
			entity, commentID = id, cid
		}
	}
	// Cross-repository image references resolve from public sources only and
	// anonymously in every queue path; the event's Sender is authored metadata,
	// not an authenticated identity.
	n := s.queue(m, m.Name, queueSpec{
		ref: ref, branch: branch, tag: tag, commit: commit,
		trigger: trigger, action: action, event: event,
		payload: string(body), occurrence: occurrence, subject: subject,
		entity: entity, commentID: commentID, batch: batch,
	})
	if n > 0 {
		s.Log.Info("ci: queued an event run", "repo", m.Name, "trigger", trigger, "action", action, "runs", n)
	}
}

// eventContext takes the filter inputs from the pinned payload. The comment's own
// body is the subject of a comment event; the issue or change body is the subject
// of an issue or change event.
func eventContext(trigger, action string, payload eventPayload, acl *access.ACL) ci.EventContext {
	event := ci.EventContext{Kind: trigger, Action: action, Sender: payload.Sender,
		Workflow: payload.Workflow, WorkflowName: payload.WorkflowName, Job: payload.Job}
	if acl != nil && payload.Sender != "" {
		event.SenderRole = acl.RoleFor(payload.Sender)
	}
	switch {
	case payload.Comment != nil:
		event.Mentions = payload.Comment.Mentions
		event.ReplyToAuthor = payload.Comment.ReplyToAuthor
		event.CommentKind = payload.Comment.Kind
		if event.CommentKind == "" {
			event.CommentKind = metadata.CommentKindComment
		}
	case payload.Issue != nil:
		event.Mentions = payload.Issue.Mentions
		event.AssigneesAdded = payload.Issue.AssigneesAdded
	case payload.Change != nil:
		event.Mentions = payload.Change.Mentions
	}
	if payload.Review != nil {
		event.ReviewState = payload.Review.State
	}
	return event
}

func clipBody(body string) (string, bool) {
	if len(body) <= maxPayloadBody {
		return body, false
	}
	return body[:maxPayloadBody], true
}

// watchSchedules checks each repository's cron entries once a minute. The occurrence
// is the minute itself, so a second check inside the same minute is a no-op and a
// server that was down simply misses that slot rather than replaying it.
func (s *Server) watchSchedules(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.runSchedules(time.Now().UTC())
		}
	}
}

func (s *Server) runSchedules(now time.Time) {
	slot := now.Truncate(time.Minute)
	repos, err := s.Repos.List()
	if err != nil {
		s.Log.Warn("ci: cannot list repositories for schedules", "err", err)
		return
	}
	for _, m := range repos {
		ref, branch, commit, err := s.defaultBranchCommit(m)
		if err != nil {
			continue
		}
		wfs, problems := ci.At(m.Git(), commit)
		if len(problems) > 0 {
			continue
		}
		for _, wf := range wfs {
			for _, schedule := range wf.Schedules {
				cron, err := ci.ParseCron(schedule.Cron)
				if err != nil || !cron.Matches(slot) {
					continue
				}
				payload := eventPayload{
					Event: "schedule", Action: "scheduled", Repository: m.Name,
					Ref: ref, Branch: branch, Commit: commit, Sender: "schedule",
					Schedule: schedule.Cron,
				}
				s.queue(m, m.Name, queueSpec{
					ref: ref, branch: branch, commit: commit, deployPages: true,
					trigger: "schedule", action: "scheduled", payload: mustJSON(payload),
					occurrence: "schedule:" + slot.Format(time.RFC3339),
				})
			}
		}
	}
}

// dispatchWorkflow queues one manual run of a workflow that declared
// workflow-dispatch. The caller has already checked the maintainer capability; this
// re-checks it so the SSH and browser surfaces cannot disagree.
func (s *Server) dispatchWorkflow(repoName, workflowPath, refName string, inputs map[string]string, actor string) (int, error) {
	m, err := s.Repos.Open(repoName)
	if err != nil {
		return 0, err
	}
	acl, err := m.ACL()
	if err != nil || acl == nil {
		return 0, fmt.Errorf("cannot read access rules for %s", repoName)
	}
	if !acl.CanTriage(actor) && (s.Identity == nil || !s.Identity.IsAdmin(actor)) {
		return 0, fmt.Errorf("%s may not run workflows in %s", actor, repoName)
	}
	refName = strings.TrimPrefix(strings.TrimSpace(refName), "refs/heads/")
	if refName == "" {
		refName = m.DefaultBranch
	}
	if refName == "" || !m.Git().ValidBranch(refName) {
		return 0, fmt.Errorf("%s is not a branch in %s", refName, repoName)
	}
	ref := "refs/heads/" + refName
	commit, err := m.Git().RevParse(ref)
	if err != nil || commit == "" {
		return 0, fmt.Errorf("%s does not exist", ref)
	}
	wfs, problems := ci.AtWithResolver(m.Git(), commit, s.imageResolver())
	if len(problems) > 0 {
		return 0, fmt.Errorf("the workflows at %s do not validate: %s", refName, strings.Join(problems, "; "))
	}
	var wf *ci.Workflow
	for _, candidate := range wfs {
		if candidate.Path == workflowPath {
			wf = candidate
			break
		}
	}
	if wf == nil {
		return 0, fmt.Errorf("%s is not a workflow at %s", workflowPath, refName)
	}
	if wf.Dispatch == nil {
		return 0, fmt.Errorf("%s does not declare workflow-dispatch", workflowPath)
	}
	var imageProblems []string
	runnable := 0
	for _, job := range wf.Jobs {
		if skip := job.SkipError(); skip != "" {
			imageProblems = append(imageProblems, skip)
			continue
		}
		runnable++
	}
	if runnable == 0 && len(imageProblems) > 0 {
		return 0, fmt.Errorf("the workflow at %s cannot run: %s", refName, strings.Join(imageProblems, "; "))
	}
	resolved, problems := wf.ResolveDispatchInputs(inputs)
	if len(problems) > 0 {
		return 0, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	runID, err := id.New(time.Now())
	if err != nil {
		return 0, err
	}
	payload := eventPayload{
		Event: "workflow_dispatch", Action: "dispatched", Repository: m.Name,
		Ref: ref, Branch: refName, Commit: commit, Sender: actor, Inputs: resolved,
	}
	n := s.queue(m, m.Name, queueSpec{
		ref: ref, branch: refName, commit: commit, deployPages: true,
		trigger: "workflow_dispatch", action: "dispatched", payload: mustJSON(payload),
		occurrence: "dispatch:" + runID, workflow: workflowPath,
	})
	return n, nil
}

func mustJSON(payload eventPayload) string {
	body, _ := json.Marshal(payload)
	return string(body)
}

// runFinished is the SSH finish callback: an armed landing and workflow-run
// triggers both look now rather than on their next sweep. It runs on the runner
// session, so it only wakes channels and never takes a write lock.
func (s *Server) runFinished() {
	s.wakeAutoMerge()
	s.wakeRunTriggers()
}

func (s *Server) wakeRunTriggers() {
	select {
	case s.runTriggerWake <- struct{}{}:
	default:
	}
}

// watchRunTriggers drains the durable run_dispatch queue. A row is inserted in the
// same transaction as the attempt, so a server crash between storing a result and
// queueing its consumers is repaired on the next sweep instead of losing the handoff.
func (s *Server) watchRunTriggers(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	s.drainRunTriggers()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.runTriggerWake:
		}
		s.drainRunTriggers()
	}
}

func (s *Server) drainRunTriggers() {
	list, err := s.Runs.PendingDispatches(128)
	if err != nil {
		s.Log.Warn("ci: cannot read pending workflow-run triggers", "err", err)
		return
	}
	for _, item := range list {
		s.dispatchRunTriggers(item.RunID, item.Status)
		if err := s.Runs.MarkDispatched(item.RunID, time.Now().UTC()); err != nil {
			s.Log.Warn("ci: cannot mark a workflow-run trigger dispatched", "run", item.RunID, "err", err)
		}
	}
}

// combinedResultContext reads the review context out of a combined-result
// producer run. The candidate ref carries the request and both tips; the merge
// commit's parents are the authoritative base and reviewed head. The request
// record supplies the display fields and followed branch when it is still present.
func combinedResultContext(m *repo.Meta, run *runs.Run) (baseTip, head string, change *payloadRequest) {
	requestID, refBase, refHead, _ := landing.ParseCandidateRef(run.Ref)
	baseTip, head = refBase, refHead
	if m != nil {
		if parents, err := m.Git().CommitParents(run.SHA); err == nil && len(parents) >= 2 {
			baseTip, head = parents[0], parents[1]
		}
	}
	change = &payloadRequest{ID: requestID, Base: run.Branch, Head: head}
	if requestID != "" && m != nil {
		change.URL = "/" + run.Repo + "/changes/" + requestID
		if req, err := metadata.GetRequest(m.Git(), requestID); err == nil && req != nil {
			change.ID = req.ID
			change.Title = req.Title
			change.State = req.State
			change.Author = req.Author
			change.HeadRef = req.HeadRef
			if change.Base == "" {
				change.Base = req.Base
			}
			if change.Head == "" {
				change.Head = req.Head
			}
		}
	}
	return baseTip, head, change
}

// dispatchRunTriggers queues every workflow that listens for this finished run's
// result. Triggered workflows run at the producer's exact commit/ref, so a from:run
// input can only consume an artifact produced from that same commit and trust
// namespace.
func (s *Server) dispatchRunTriggers(runID, status string) {
	run, err := s.Runs.Get(runID)
	if err != nil {
		s.Log.Warn("ci: cannot read a finished run for workflow-run triggers", "run", runID, "err", err)
		return
	}
	if run == nil {
		return
	}
	combined := strings.HasPrefix(run.Ref, runs.CandidateRefRoot)
	if combined && run.Trigger == "workflow_run" {
		// A consumer of a combined result runs at the candidate ref. Letting its
		// own result fire workflow-run triggers again would make a failed repair
		// loop on itself; only the combined-result producer hands off.
		return
	}
	var action string
	switch status {
	case runs.StatusSuccess:
		action = "succeeded"
	case runs.StatusCanceled:
		action = "canceled"
	case runs.StatusFailed, runs.StatusError:
		action = "failed"
	default:
		return
	}
	m, err := s.Repos.Open(run.Repo)
	if err != nil {
		s.Log.Warn("ci: cannot open repository for workflow-run triggers", "repo", run.Repo, "err", err)
		return
	}
	wfs, problems := ci.At(m.Git(), run.SHA)
	if len(problems) > 0 {
		s.Log.Warn("ci: workflows at a finished run's commit do not validate", "repo", run.Repo, "run", run.ID)
		return
	}
	runURL := "/" + run.Repo + "/runs/" + run.ID
	logURL := runURL + "/log"
	if run.Attempts > 0 {
		logURL += fmt.Sprintf("?attempt=%d", run.Attempts)
	}
	failure, failureMessage := run.Failure, run.FailureMessage
	var failedStep *payloadStep
	if run.Attempts > 0 {
		rec, recErr := s.Runs.Attempt(run.ID, run.Attempts)
		if recErr != nil {
			s.Log.Warn("ci: cannot read a finished run's attempt for workflow-run triggers",
				"run", run.ID, "attempt", run.Attempts, "err", recErr)
		}
		if rec != nil {
			if rec.Failure != "" {
				failure = rec.Failure
			}
			if rec.FailureMessage != "" {
				failureMessage = rec.FailureMessage
			}
			if action == "failed" {
				for i, step := range rec.Steps {
					if step.Exit != 0 {
						failedStep = &payloadStep{Number: i + 1, Name: step.Name, ExitCode: step.Exit}
						break
					}
				}
			}
		}
	}
	payload := eventPayload{
		Event: "workflow_run", Action: action, Repository: run.Repo,
		Ref: run.Ref, Branch: run.Branch, Commit: run.SHA,
		RunID: run.ID, Workflow: run.Workflow, WorkflowName: run.WorkflowName,
		Job: run.Job, RunStatus: status,
		RunURL: runURL, LogURL: logURL,
		RunAttempt: run.Attempts, RunExitCode: run.ExitCode,
		Failure: failure, FailureMessage: failureMessage, FailedStep: failedStep,
	}
	if combined {
		baseTip, head, change := combinedResultContext(m, run)
		payload.BaseSHA = baseTip
		payload.HeadSHA = head
		payload.CandidateRef = run.Ref
		payload.CandidateCommit = run.SHA
		payload.Change = change
	}
	for _, wf := range wfs {
		if wf.WorkflowsDone == nil {
			continue
		}
		event := ci.EventContext{
			Kind: "workflow_run", Action: action,
			Workflow: run.Workflow, WorkflowName: run.WorkflowName, Job: run.Job,
			Combined: combined,
		}
		if !wf.AppliesToEvent(event) {
			continue
		}
		n := s.queue(m, m.Name, queueSpec{
			ref: run.Ref, branch: run.Branch, tag: run.Tag, commit: run.SHA,
			annotated: run.TagAnnotated,
			trigger:   "workflow_run", action: action, event: event,
			payload: mustJSON(payload), occurrence: "workflow-run:" + run.ID + ":" + action,
			triggerRun: run.ID,
		})
		if n > 0 {
			s.Log.Info("ci: queued workflow-run event runs", "repo", m.Name, "workflow", wf.Path, "runs", n)
		}
	}
}
