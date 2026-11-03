package hook

// What a job may write.
//
// A run credential authenticates as the account the job acts as, but it is not that
// account's key: it exists for one job, in one repository, until the run ends. The
// role still decides what the account may do — the credential does not widen it — and
// this file is the one place that turns a metadata diff into that decision.
//
// The rule is the browser's write surface, moved to the push boundary. The browser
// already lets a contributor comment, open a change from a branch they may push, and
// lets an eligible approver approve; everything else it does is a maintainer action.
// A job gets the same list and no more, which is what makes it safe to hand a bot a
// key without handing it the role that used to be the only way to write metadata.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/metadata"
)

// lookupRunCredential resolves the fingerprint a session authenticated with to the
// job it belongs to, or nil when the session used an account key. An expired
// credential reads as absent: the row is swept later, and the refusal it produces is
// the same one an unknown key gives.
// isRequestFile reports whether a path is a change request's own file. It is spelled
// out here rather than assumed from a prefix so a future file beside request.md is
// not silently treated as one.
func isRequestFile(path string) bool {
	return strings.HasPrefix(path, metadata.RequestsDir+"/") && strings.HasSuffix(path, "/request.md")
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
	return store.RunCredential(fingerprint, time.Now().UTC())
}

// scopedMetadata reports what a push to the issues branch may not contain when it
// came from a run credential.
//
// The rule is the account's capabilities, asked the way the browser asks them. A
// credential does not make the account stronger or weaker: a maintainer may do what a
// maintainer may do, a contributor may file issues, comment, open a change from a
// branch it could push, and manage the items it wrote, and an account that may approve
// may approve. The credential replaces exactly one requirement — that writing the
// issues branch at all needs maintain — and adds no rule of its own.
func scopedMetadata(g *git.Repo, c change, acl *access.ACL, actor string) []string {
	if c.old == "" || c.old == git.ZeroSHA {
		return []string{"a job cannot create the issues branch; it must already exist"}
	}
	// Triaging other people's items covers every write the issues branch carries, so a
	// maintainer needs nothing further: what a key may do, a credential may do.
	if acl.CanTriage(actor) {
		return nil
	}
	status, err := g.DiffStatus(c.old, c.new)
	if err != nil {
		return []string{"cannot check what this job's push writes: " + err.Error()}
	}
	paths := make([]string, 0, len(status))
	for path := range status {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	var problems []string
	for _, path := range paths {
		change := status[path]
		switch {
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
					"%s: a job writes as %s, and this comment says %s", path, actor, author))
			}
		case isIssueFile(path):
			id, _ := metadata.IssueIDFromPath(path)
			if change == "A" {
				// Filing an issue is part of discussing.
				if !acl.CanDiscuss(actor) {
					problems = append(problems, fmt.Sprintf(
						"%s: %s may not file an issue in this repository", path, actor))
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
					"%s: a job opens a change as %s, and this one says %s", path, actor, req.Author))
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
		case metadata.ApprovalPath(path) != "":
			// approvalOwnership already requires the file to name the actor; this is
			// the eligibility the browser checks, which the push boundary used to get
			// for free from "writing the issues branch requires maintain".
			if !acl.CanApprove(actor) {
				problems = append(problems, fmt.Sprintf(
					"%s: %s may not approve changes here", path, actor))
			}
		default:
			problems = append(problems, fmt.Sprintf(
				"%s: a job may write a comment, an issue, a change request, or an approval", path))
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
