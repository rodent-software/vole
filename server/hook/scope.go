package hook

// What a session may write to the issues branch.
//
// There are two ways to write there: the browser, one action at a time through a
// handler that asks the account's capability, and a push, which is this file. They
// have to offer the same actions for the same account, so both ask the ACL the same
// questions — CanDiscuss, CanOpenRequest, CanTriage, CanApprove — and this is the
// push boundary's half of that: a whole diff, checked path by path.
//
// Before this existed, "writing the issues branch requires maintain" stood in for the
// per-path rules, which is why only the browser could offer a contributor an issue or
// a comment. The rules were always expressible; they just had not been asked here.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/metadata"
)

// lookupRunCredential resolves the fingerprint a session authenticated with to the
// job it belongs to, or nil when the session used an account key. An expired
// credential reads as absent: the row is swept later, and the refusal it produces is
// the same one an unknown key gives.
// isRequestFile reports whether a path is a change request's own file. It is spelled
// out here rather than assumed from a prefix so a future file beside change.md is
// not silently treated as one.
func isRequestFile(path string) bool {
	return strings.HasPrefix(path, metadata.ChangesDir+"/") && strings.HasSuffix(path, "/change.md")
}

func lookupRunCredential(cfg Config, fingerprint string) (*runs.RunCredential, error) {
	if cfg.RunsDB == "" {
		return nil, nil
	}
	open := openRuns(cfg.RunsDB)
	store, err := open()
	if err != nil {
		return nil, err
	}
	defer store.Close()
	// An instance that has never run CI has no queue tables. The reader cannot
	// create them, so a missing queue reads as "no job credential" — the same
	// answer an unknown fingerprint gives.
	ready, err := store.HasQueue()
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, nil
	}
	return store.RunCredential(fingerprint, time.Now().UTC())
}

// writableMetadata reports what a push to the issues branch may not contain. It is
// called for every session, key or run credential: the credential changes how a job
// authenticates, not what the account may do.
//
// A maintainer may do what a maintainer may do, which is every write the branch
// carries; the one rule that applies to everybody is that an approval must be
// somebody else's. A contributor may discuss, file an issue, manage the item it wrote,
// and open a change from a branch it could have pushed, which is exactly what the
// browser offers the same account.
func writableMetadata(g *git.Repo, c change, acl *access.ACL, actor string) []string {
	if c.old == "" || c.old == git.ZeroSHA {
		// Nothing to compare against: the branch does not exist yet, and creating it is
		// a maintainer's act, exactly as creating it from the browser is. The one
		// exception is a runner attaching release pointers to a repository whose
		// metadata branch is empty: the tree must contain nothing but releases/, so the
		// branch cannot be used as a side door for issues or change requests.
		if acl.CanTriage(actor) {
			return nil
		}
		if acl.CanReport(actor) {
			entries, err := g.LsTreeR(c.new)
			if err != nil {
				return []string{"cannot read the new issues branch: " + err.Error()}
			}
			onlyReleases := len(entries) > 0
			for _, e := range entries {
				if !metadata.IsReleasePath(e.Name) {
					onlyReleases = false
					break
				}
			}
			if onlyReleases {
				return nil
			}
		}
		return []string{"creating the issues branch needs a maintainer; it must already exist"}
	}
	status, err := g.DiffStatus(c.old, c.new)
	if err != nil {
		return []string{"cannot check what this push writes: " + err.Error()}
	}
	paths := make([]string, 0, len(status))
	for path := range status {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	var problems []string
	for _, path := range paths {
		change := status[path]
		// A change request's author is fixed when the request is opened. Letting it
		// change afterwards would let a later metadata push rewrite who authored the
		// request, so it is immutable once the request exists.
		if isRequestFile(path) && change == "M" {
			id, _ := metadata.RequestIDFromPath(path)
			oldReq, _, _ := metadata.LoadRequestAt(g, c.old, id)
			newReq, _, _ := metadata.LoadRequestAt(g, c.new, id)
			if oldReq != nil && newReq != nil && oldReq.Author != newReq.Author {
				problems = append(problems, fmt.Sprintf(
					"%s: the author of a change request cannot be changed (was %s)", path, oldReq.Author))
			}
		}
		// An approval is an account's statement about its own review, whether it arrives
		// through the browser or a push. approvalOwnership already requires the file to
		// name the actor, and ValidateRequests already refuses one that approves its
		// author's own change; what this adds is the eligibility the browser's approve
		// button asks for, which the push boundary used to get for free from "writing the
		// issues branch requires maintain".
		if metadata.ApprovalPath(path) != "" {
			if change == "A" && !acl.CanApprove(actor) {
				problems = append(problems, fmt.Sprintf(
					"%s: %s may not approve changes here", path, actor))
			}
			continue
		}
		// A review draft is one account's unfinished work. Only that account may
		// write or remove it; even a maintainer should not edit somebody else's
		// draft through a push.
		if info, ok := metadata.ParseReviewDraftPath(path); ok {
			if !acl.CanDiscuss(actor) {
				problems = append(problems, fmt.Sprintf(
					"%s: %s may not review changes in this repository", path, actor))
				continue
			}
			if info.Author != actor {
				problems = append(problems, fmt.Sprintf(
					"%s: %s may not change %s's review draft", path, actor, info.Author))
			}
			continue
		}
		// Everything else on the branch is a maintainer's to write: triage covers
		// issues, changes, and the files they carry.
		if acl.CanTriage(actor) {
			continue
		}
		switch {
		case metadata.IsIssueAttachmentPath(path), metadata.IsRequestAttachmentPath(path):
			// An attachment belongs to the issue, change, or comment it sits
			// beside. Adding or removing one is as much the owner's edit as
			// editing the body, and follows the same authorship rule.
			var (
				info  metadata.AttachmentPathInfo
				isReq bool
				owner string
				found bool
			)
			if i, ok := metadata.ParseIssueAttachmentPath(path); ok {
				info = i
			} else if i, ok := metadata.ParseRequestAttachmentPath(path); ok {
				info, isReq = i, true
			} else {
				problems = append(problems, fmt.Sprintf("%s: not an attachment path", path))
				continue
			}
			ownerPath := ""
			if isReq {
				if info.ReviewID != "" && info.CommentID != "" {
					ownerPath = metadata.ReviewCommentPath(info.ID, info.ReviewID, info.CommentID)
				} else if info.CommentID != "" {
					ownerPath = metadata.RequestCommentPath(info.ID, info.CommentID)
				} else {
					ownerPath = metadata.ChangesDir + "/" + info.ID + "/change.md"
				}
			} else {
				if info.CommentID != "" {
					ownerPath = metadata.IssueCommentPath(info.ID, info.CommentID)
				} else {
					ownerPath = metadata.IssuesDir + "/" + info.ID + "/issue.md"
				}
			}
			for _, commit := range []string{c.old, c.new} {
				if commit == "" || commit == git.ZeroSHA {
					continue
				}
				if a, ok := authorAt(g, commit, ownerPath); ok {
					owner, found = a, true
					break
				}
			}
			if !found {
				problems = append(problems, fmt.Sprintf(
					"%s: cannot read whose attachment this is", path))
				continue
			}
			if owner != actor {
				problems = append(problems, fmt.Sprintf(
					"%s: %s may not change attachments on %s's item", path, actor, owner))
			}
		case metadata.IsRequestThreadPath(path):
			// Resolving or reopening a finding is collaborative review state, not
			// the author's words: any account that may discuss may change it, but the
			// record has to name the account making the change.
			if change == "D" {
				problems = append(problems, fmt.Sprintf("%s: a resolution record cannot be removed", path))
				continue
			}
			if !acl.CanDiscuss(actor) {
				problems = append(problems, fmt.Sprintf(
					"%s: %s may not resolve findings in this repository", path, actor))
				continue
			}
			reqID, rootID, ok := metadata.RequestThreadIDs(path)
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: not a thread path", path))
				continue
			}
			req, found, err := metadata.LoadRequestAt(g, c.new, reqID)
			if err != nil || !found || req == nil {
				problems = append(problems, fmt.Sprintf("%s: cannot read the finding being resolved", path))
				continue
			}
			ts, ok := req.Threads[rootID]
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: cannot read the resolution record", path))
				continue
			}
			if ts.By != actor {
				problems = append(problems, fmt.Sprintf(
					"%s: this push writes as %s, and this resolution says %s", path, actor, ts.By))
			}
		case metadata.IsIssueCommentPath(path), metadata.IsRequestCommentPath(path):
			// Adding a comment is discussing. Changing or removing one is the author's,
			// and commentOwnership already checked that against the old blob.
			if change != "A" {
				continue
			}
			if !acl.CanDiscuss(actor) {
				problems = append(problems, fmt.Sprintf(
					"%s: %s may not discuss in this repository", path, actor))
				continue
			}
			author, ok := authorAt(g, c.new, path)
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: cannot read whose comment this is", path))
				continue
			}
			if author != actor {
				problems = append(problems, fmt.Sprintf(
					"%s: this push writes as %s, and this comment says %s", path, actor, author))
			}
		case metadata.IsRequestReviewPath(path):
			if change != "A" {
				continue
			}
			if !acl.CanDiscuss(actor) {
				problems = append(problems, fmt.Sprintf(
					"%s: %s may not review changes in this repository", path, actor))
				continue
			}
			author, ok := authorAt(g, c.new, path)
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: cannot read whose review this is", path))
				continue
			}
			if author != actor {
				problems = append(problems, fmt.Sprintf(
					"%s: this push writes as %s, and this review says %s", path, actor, author))
			}
		case isIssueFile(path):
			id, _ := metadata.IssueIDFromPath(path)
			if change == "D" {
				// An issue is closed, not removed; the browser offers no delete, and
				// neither does the CLI.
				problems = append(problems, fmt.Sprintf("%s: an issue cannot be removed", path))
				continue
			}
			if change == "A" {
				// Filing an issue is part of discussing, and the author is this push:
				// the browser fills that field in from the session, so a push has to
				// put the same name there.
				if !acl.CanDiscuss(actor) {
					problems = append(problems, fmt.Sprintf(
						"%s: %s may not file an issue in this repository", path, actor))
					continue
				}
				if author, ok := authorAt(g, c.new, path); !ok || author != actor {
					problems = append(problems, fmt.Sprintf(
						"%s: this push files the issue as %s", path, actor))
				}
				continue
			}
			// State, labels, assignees, and the description: a maintainer may triage
			// any issue (handled above), and an author may manage their own.
			old, found, err := metadata.LoadIssueAtCommit(g, c.old, id)
			if err != nil || !found || old == nil {
				problems = append(problems, fmt.Sprintf("%s: cannot read the issue being changed", path))
				continue
			}
			if old.Author != actor {
				problems = append(problems, fmt.Sprintf(
					"%s: %s may not change an issue filed by %s", path, actor, old.Author))
			}
		case isRequestFile(path):
			id, _ := metadata.RequestIDFromPath(path)
			old, _, err := metadata.LoadRequestAt(g, c.old, id)
			if change == "M" {
				if err != nil || old == nil {
					problems = append(problems, fmt.Sprintf("%s: cannot read the change being changed", path))
					continue
				}
				if old.Author != actor {
					problems = append(problems, fmt.Sprintf(
						"%s: %s may not change a change opened by %s", path, actor, old.Author))
				}
				continue
			}
			if change != "A" {
				problems = append(problems, fmt.Sprintf("%s: a job may not remove a change request", path))
				continue
			}
			req, found, err := metadata.LoadRequestAt(g, c.new, id)
			if err != nil || !found || req == nil {
				problems = append(problems, fmt.Sprintf("%s: cannot read the change request: %v", path, err))
				continue
			}
			if !acl.CanOpenRequest(actor) {
				problems = append(problems, fmt.Sprintf(
					"%s: %s may not open a change in this repository", path, actor))
				continue
			}
			if req.Author != actor {
				problems = append(problems, fmt.Sprintf(
					"%s: this push opens a change as %s, and this one says %s", path, actor, req.Author))
			}
			// A contributor proposes a branch it could have pushed itself. A bare
			// commit is the maintainer form, and a contributor has no business
			// pointing at one.
			switch {
			case req.HeadRef == "":
				problems = append(problems, fmt.Sprintf(
					"%s: a contribution must follow a branch, not a bare commit", path))
			case !access.IsContributorRef(actor, "refs/heads/"+req.HeadRef):
				problems = append(problems, fmt.Sprintf(
					"%s: %s may only propose a branch under %s",
					path, actor, access.ContributorBranchPrefix(actor)))
			}
		case metadata.IsReleasePath(path):
			// A runner writes the pointers for the artifacts its own job built. The
			// pointer hygiene check still runs over the whole branch, so a pointer
			// whose object was never uploaded cannot be published this way either.
			if !acl.CanReport(actor) {
				problems = append(problems, fmt.Sprintf(
					"%s: %s may not attach release artifacts in this repository", path, actor))
			}
		default:
			problems = append(problems, fmt.Sprintf(
				"%s: a contributor may write a comment, an issue, or a change request", path))
		}
	}
	return problems
}

// authorAt reads the author of a metadata file at a commit.
func authorAt(g *git.Repo, commit, path string) (string, bool) {
	raw, err := g.BlobAt(commit, path)
	if err != nil {
		return "", false
	}
	author, err := metadata.AuthorOf(raw)
	if err != nil {
		return "", false
	}
	return author, true
}

// isIssueFile reports whether path is an issue's own file rather than one of its
// comments.
func isIssueFile(path string) bool {
	if _, ok := metadata.IssueIDFromPath(path); !ok {
		return false
	}
	return !metadata.IsIssueCommentPath(path)
}
