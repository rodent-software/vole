package client

import (
	"fmt"
	"strings"

	"github.com/rodent-software/vole/internal/format"
	"github.com/rodent-software/vole/metadata"
)

// ResolveHead turns a branch, tag or commit into the full id an approval will
// name. Ambiguous short ids are refused rather than guessed.
func ResolveHead(b *Branch, rev string) (string, error) {
	if rev == "" {
		rev = "HEAD"
	}
	out, err := b.Repo.RevParseFull(rev)
	if err != nil || out == "" {
		return "", fmt.Errorf("%q does not name a commit", rev)
	}
	return out, nil
}

// ResolveRequestCommentID resolves a typed comment id against one request's
// thread, the way issue and comment ids are resolved: a prefix is enough, and an
// ambiguous one names its matches instead of guessing.
func ResolveRequestCommentID(b *Branch, requestID, given string) (string, error) {
	given = strings.ToUpper(strings.TrimSpace(given))
	if given == "" {
		return "", fmt.Errorf("a comment id is required")
	}
	r, err := metadata.FindRequest(b.Repo, requestID)
	if err != nil {
		return "", err
	}
	var matches []string
	for _, cm := range r.Comments {
		if cm.ID == given {
			return cm.ID, nil
		}
		if strings.HasPrefix(cm.ID, given) {
			matches = append(matches, cm.ID)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", fmt.Errorf("no comment matching %q on %s", given, requestID)
	default:
		return "", fmt.Errorf("%q matches %d comments: %s", given, len(matches), strings.Join(matches, ", "))
	}
}

// MergeLine answers the question the review page answers, from the clone: does
// this head still merge into its base? It says nothing it cannot check, and says
// so when the head has not been fetched — a reviewer who has not run `git fetch`
// should learn that rather than read an unchecked branch as clean.
func MergeLine(b *Branch, r *metadata.Request) string {
	if !r.Open() || r.Head == "" {
		return ""
	}
	if head, _ := b.Repo.RevParse(r.Head); head == "" {
		return fmt.Sprintf("cannot check: %s is not in this clone (git fetch %s)", format.ID(r.Head), b.Remote)
	}
	base := ""
	for _, ref := range []string{"refs/remotes/" + b.Remote + "/" + r.Base, "refs/heads/" + r.Base} {
		if sha, _ := b.Repo.RevParse(ref); sha != "" {
			base = sha
			break
		}
	}
	if base == "" {
		return ""
	}
	paths, err := b.Repo.MergeConflicts(base, r.Head)
	if err != nil {
		return ""
	}
	if len(paths) > 0 {
		return fmt.Sprintf("CONFLICT with %s in %s — rebase before landing", r.Base, strings.Join(paths, ", "))
	}
	return fmt.Sprintf("clean against %s", r.Base)
}

// AnchorFor computes the anchor a review comment will carry: the blob of the file
// on the side being reviewed, and a check that the line exists in it. It requires
// the commits in the clone — the reviewer was looking at them — and says so rather
// than writing an anchor it cannot compute.
func AnchorFor(b *Branch, r *metadata.Request, path string, line int, side string) (*metadata.Anchor, error) {
	if side != "new" && side != "old" {
		return nil, fmt.Errorf("--side must be new (the head's file) or old (what it changed from)")
	}
	head, _ := b.Repo.RevParse(r.Head)
	if head == "" {
		return nil, fmt.Errorf("%s is not in this clone; git fetch %s before commenting on a line",
			format.ID(r.Head), b.Remote)
	}
	commit := head
	if side == "old" {
		base := ""
		for _, ref := range []string{"refs/remotes/" + b.Remote + "/" + r.Base, "refs/heads/" + r.Base} {
			if sha, _ := b.Repo.RevParse(ref); sha != "" {
				base = sha
				break
			}
		}
		if base == "" {
			return nil, fmt.Errorf("cannot find %s in this clone; it is the old side of the review (git fetch %s)", r.Base, b.Remote)
		}
		mb, err := b.Repo.MergeBase(base, head)
		if err != nil || mb == "" {
			return nil, fmt.Errorf("cannot find where %s diverged from %s", r.Base, format.ID(head))
		}
		commit = mb
	}
	blob, err := b.Repo.RevParseAny(commit + ":" + path)
	if err != nil || blob == "" {
		return nil, fmt.Errorf("%s does not exist on the %s side (%s)", path, side, format.ID(commit))
	}
	content, err := b.Repo.BlobBySHA(blob)
	if err != nil {
		return nil, err
	}
	lines := strings.Count(string(content), "\n")
	if !strings.HasSuffix(string(content), "\n") && len(content) > 0 {
		lines++
	}
	if line > lines {
		return nil, fmt.Errorf("%s has %d line(s) on the %s side; --line %d is past the end", path, lines, side, line)
	}
	return &metadata.Anchor{Path: path, Side: side, Line: line, Blob: blob}, nil
}
