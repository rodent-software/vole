package metadata

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"rodent.software/vole/core/git"
)

// ReviewMigrationReport describes what one review-format migration changed.
type ReviewMigrationReport struct {
	Requests            int
	LegacyFindings      int
	ReviewsCreated      int
	CommentsMoved       int
	DiscussionRewritten int
	AttachmentsMoved    int
	Changed             bool
	Commit              string
}

// MigrateReviewFormat converts the legacy finding-comment layout into submitted
// reviews in one metadata commit. Legacy finding or anchored comments (and their
// replies) move under a synthetic review grouped by author and reviewed head. The
// review id is the earliest root comment id, preserving links and thread ids.
// The commit carries a marker the server skips when emitting workflow events.
func MigrateReviewFormat(g *git.Repo, actor string, dryRun bool) (*ReviewMigrationReport, error) {
	if strings.TrimSpace(actor) == "" {
		actor = "migration"
	}
	transform := func(files map[string][]byte) (*ReviewMigrationReport, error) {
		report := &ReviewMigrationReport{}
		contents := make(map[string]string, len(files))
		for p, b := range files {
			contents[p] = string(b)
		}
		// Find every request directory under changes/.
		requestIDs := map[string]bool{}
		for p := range contents {
			if !strings.HasPrefix(p, ChangesDir+"/") {
				continue
			}
			parts := strings.Split(p, "/")
			if len(parts) >= 3 && parts[1] != "" {
				requestIDs[parts[1]] = true
			}
		}
		ids := make([]string, 0, len(requestIDs))
		for id := range requestIDs {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, reqID := range ids {
			reqHead := legacyRequestHead(contents, reqID)
			// Load discussion comments from legacy comments/ path.
			prefix := ChangesDir + "/" + reqID + "/" + commentDir + "/"
			comments := map[string]Comment{}
			commentPaths := map[string]string{}
			for p := range contents {
				if !strings.HasPrefix(p, prefix) || !strings.HasSuffix(p, ".md") {
					continue
				}
				rel := strings.TrimPrefix(p, prefix)
				if strings.Contains(rel, "/") {
					continue
				}
				cid := strings.TrimSuffix(rel, ".md")
				if !validULID(cid) {
					continue
				}
				c, prob := parseLegacyRequestComment(cid, contents[p], p)
				if prob != "" {
					return nil, fmt.Errorf("%s", prob)
				}
				comments[cid] = c
				commentPaths[cid] = p
			}
			if len(comments) == 0 {
				continue
			}
			report.Requests++
			reviewRoots := map[string]bool{}
			for id, c := range comments {
				if c.ReplyTo == "" && (c.IsFinding() || c.Anchor != nil) {
					reviewRoots[id] = true
				}
			}
			inReview := func(c Comment) (string, bool) {
				seen := map[string]bool{}
				for {
					if seen[c.ID] {
						return "", false
					}
					seen[c.ID] = true
					if reviewRoots[c.ID] {
						return c.ID, true
					}
					if c.ReplyTo == "" {
						return "", false
					}
					parent, ok := comments[c.ReplyTo]
					if !ok {
						return "", false
					}
					c = parent
				}
			}
			type group struct {
				reviewID string
				root     Comment
				members  []Comment
			}
			groups := map[string]*group{}
			discussion := []Comment{}
			reviewOfComment := map[string]string{}
			for _, c := range comments {
				rootID, ok := inReview(c)
				if !ok {
					discussion = append(discussion, c)
					continue
				}
				root := comments[rootID]
				head := root.Head
				if head == "" {
					head = reqHead
				}
				key := root.Author + "\x00" + head
				g := groups[key]
				if g == nil {
					r := root
					if r.Head == "" {
						r.Head = head
					}
					g = &group{reviewID: rootID, root: r}
					groups[key] = g
				}
				g.members = append(g.members, c)
				reviewOfComment[c.ID] = g.reviewID
			}
			// Rewrite discussion comments to the new strict shape.
			for _, c := range discussion {
				oldPath := commentPaths[c.ID]
				c.Kind = ""
				c.Severity = ""
				c.Head = ""
				c.Anchor = nil
				raw, err := RenderComment(&c)
				if err != nil {
					return nil, err
				}
				if string(files[oldPath]) != string(raw) {
					report.DiscussionRewritten++
				}
				files[oldPath] = raw
			}
			// Create synthetic reviews and move their comments.
			reviewIDs := make([]string, 0, len(groups))
			for _, g := range groups {
				reviewIDs = append(reviewIDs, g.reviewID)
			}
			sort.Strings(reviewIDs)
			seenGroups := map[string]bool{}
			for _, rid := range reviewIDs {
				var g *group
				for _, cand := range groups {
					if cand.reviewID == rid {
						g = cand
						break
					}
				}
				if g == nil || seenGroups[rid] {
					continue
				}
				seenGroups[rid] = true
				report.LegacyFindings++
				head := g.root.Head
				if head == "" {
					head = reqHead
				}
				if head == "" || !shaRE.MatchString(head) {
					return nil, fmt.Errorf("requests: legacy review on %s has no valid head to pin", reqID)
				}
				reviewPath := RequestReviewPath(reqID, g.reviewID)
				if _, exists := files[reviewPath]; !exists {
					raw, err := renderReviewRecord(Review{
						ID: g.reviewID, Author: g.root.Author, Created: g.root.Created,
						State: ReviewStateCommented, Head: head,
					})
					if err != nil {
						return nil, err
					}
					files[reviewPath] = raw
					report.ReviewsCreated++
				}
				sort.Slice(g.members, func(i, j int) bool { return commentBefore(g.members[i], g.members[j]) })
				for _, c := range g.members {
					oldPath := commentPaths[c.ID]
					delete(files, oldPath)
					if c.Head == "" {
						c.Head = head
					}
					c.Kind = ""
					c.Severity = ""
					newPath := ReviewCommentPath(reqID, g.reviewID, c.ID)
					raw, err := RenderReviewComment(&c)
					if err != nil {
						return nil, err
					}
					files[newPath] = raw
					report.CommentsMoved++
					// Move comment attachments with the comment.
					oldPrefix := ChangesDir + "/" + reqID + "/" + commentDir + "/" + c.ID + "/attachments/"
					newPrefix := ChangesDir + "/" + reqID + "/" + reviewDir + "/" + g.reviewID + "/" + commentDir + "/" + c.ID + "/attachments/"
					for p := range files {
						if strings.HasPrefix(p, oldPrefix) {
							files[newPrefix+strings.TrimPrefix(p, oldPrefix)] = files[p]
							delete(files, p)
							report.AttachmentsMoved++
						}
					}
				}
			}
		}
		if report.ReviewsCreated > 0 || report.CommentsMoved > 0 || report.DiscussionRewritten > 0 || report.AttachmentsMoved > 0 {
			report.Changed = true
		}
		if report.Changed {
			newContents := make(map[string]string, len(files))
			for p, b := range files {
				newContents[p] = string(b)
			}
			if _, err := ParseRequests(newContents); err != nil {
				return nil, fmt.Errorf("migrated tree is invalid: %w", err)
			}
		}
		return report, nil
	}

	var report *ReviewMigrationReport
	if dryRun {
		head, err := g.RevParse(Ref)
		if err != nil {
			return nil, err
		}
		if head == "" {
			return &ReviewMigrationReport{}, nil
		}
		files, err := readRepoTargetFiles(g, head)
		if err != nil {
			return nil, err
		}
		return transform(files)
	}
	commit, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := transform(files)
		if err != nil {
			return err
		}
		report = r
		if !r.Changed {
			return ErrNoChange
		}
		return nil
	}, "request: migrate review format [vole-review-migration]", actor)
	if errors.Is(err, ErrNoChange) {
		if report == nil {
			report = &ReviewMigrationReport{}
		}
		return report, nil
	}
	if err != nil {
		return nil, err
	}
	report.Commit = commit
	return report, nil
}

// readRepoTargetFiles loads every blob at a commit without moving any ref.
func readRepoTargetFiles(g *git.Repo, commit string) (map[string][]byte, error) {
	entries, err := g.LsTreeR(commit)
	if err != nil {
		return nil, err
	}
	var paths, shas []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name, ChangesDir+"/") {
			continue
		}
		paths = append(paths, e.Name)
		shas = append(shas, e.SHA)
	}
	contents, err := readBlobs(g, paths, shas)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(contents))
	for p, s := range contents {
		out[p] = []byte(s)
	}
	return out, nil
}

func legacyRequestHead(contents map[string]string, requestID string) string {
	raw, ok := contents[ChangesDir+"/"+requestID+"/"+changeName]
	if !ok {
		return ""
	}
	head, _, err := Split([]byte(raw))
	if err != nil {
		return ""
	}
	var m requestMeta
	if err := Decode(head, &m); err != nil {
		return ""
	}
	return strings.TrimSpace(m.Head)
}

func validULID(id string) bool {
	if len(id) != 26 {
		return false
	}
	for _, r := range id {
		if !((r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z' && r != 'I' && r != 'L' && r != 'O' && r != 'U')) {
			return false
		}
	}
	return true
}
