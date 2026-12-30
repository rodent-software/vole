package landing

// The combined result: the commit a non-fast-forward landing would write, published
// so CI can build it before anybody merges.
//
// A landing cannot be tested by testing the request head. Once the base has moved,
// the tree that lands is MergeTree(baseTip, head), a commit that exists nowhere until
// this file writes it. The commit is published under refs/vole/candidates/ because a
// runner fetches a commit by id and an unreferenced commit is not fetchable; the ref
// is outside refs/heads and refs/tags, so it cannot be pushed and never appears in a
// branch listing.
//
// The ref name is the identity: it carries the request, the base tip and the head,
// so publishing the same landing twice reuses the first commit and a base move needs
// no bookkeeping to know the old result is stale.

import (
	"fmt"
	"regexp"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/metadata"
)

// CandidateRoot is the server-only namespace a combined result is published under.
const CandidateRoot = "refs/vole/candidates/"

var candidateTipRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Candidate is one published combined result.
type Candidate struct {
	// Ref is the server-only ref whose tip is SHA.
	Ref string
	// SHA is the merge commit: its parents are BaseTip and Head, in that order.
	SHA string
	// BaseTip and Head are the two sides that were merged.
	BaseTip string
	Head    string
}

// ParseCandidateRef reverses CandidateRef: it reports the change request and the
// two tips encoded in a candidate ref. A contributor-derived candidate keeps the
// account namespace before the request id. It reports false for a ref outside the
// candidate namespace or one that is not shaped like a candidate.
func ParseCandidateRef(ref string) (requestID, baseTip, head string, ok bool) {
	rest, ok := strings.CutPrefix(ref, CandidateRoot)
	if !ok || rest == "" {
		return "", "", "", false
	}
	if after, contrib := strings.CutPrefix(rest, "contrib/"); contrib {
		parts := strings.SplitN(after, "/", 3)
		if len(parts) != 3 || parts[0] == "" || parts[1] == "" {
			return "", "", "", false
		}
		rest = parts[1] + "/" + parts[2]
	}
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) != 2 || parts[0] == "" {
		return "", "", "", false
	}
	tips := strings.SplitN(parts[1], "-", 2)
	if len(tips) != 2 || !candidateTipRE.MatchString(tips[0]) || !candidateTipRE.MatchString(tips[1]) {
		return "", "", "", false
	}
	return parts[0], tips[0], tips[1], true
}

// CandidateRef is the ref a combined result for this request and these two tips is
// published under. A contributor's head keeps its own namespace, so the runner's
// cache separation treats the build as untrusted without a second field on the run.
func CandidateRef(req *metadata.Request, baseTip, head string) string {
	if name, ok := access.ContributorRefName("refs/heads/" + req.HeadRef); ok {
		return fmt.Sprintf("%scontrib/%s/%s/%s-%s", CandidateRoot, name, req.ID, baseTip, head)
	}
	return fmt.Sprintf("%s%s/%s-%s", CandidateRoot, req.ID, baseTip, head)
}

// EnsureCandidate publishes the combined result for req, or returns the one already
// published for these two tips. conflicts is non-empty when the two sides do not
// merge cleanly; nothing is published in that case, because a server-side conflict
// resolution would be a commit nobody reviewed.
//
// It is create-only: two callers racing to publish the same landing both end up
// using the commit the first one wrote, and neither has to know the other exists.
func EnsureCandidate(repo *git.Repo, req *metadata.Request, baseTip, head string) (*Candidate, []string, error) {
	if repo == nil {
		return nil, nil, fmt.Errorf("no repository to publish a combined result in")
	}
	if req == nil || req.ID == "" {
		return nil, nil, fmt.Errorf("no change request to publish a combined result for")
	}
	if baseTip == "" || head == "" {
		return nil, nil, fmt.Errorf("a combined result needs both a base tip and a head")
	}
	ref := CandidateRef(req, baseTip, head)
	existing, err := repo.RevParseRaw(ref)
	if err != nil {
		return nil, nil, err
	}
	if existing != "" {
		if ok, err := validCandidate(repo, existing, baseTip, head); err != nil {
			return nil, nil, err
		} else if ok {
			return &Candidate{Ref: ref, SHA: existing, BaseTip: baseTip, Head: head}, nil, nil
		}
	}

	tree, conflicts, err := repo.MergeTree(baseTip, head)
	if err != nil {
		return nil, nil, err
	}
	if len(conflicts) > 0 {
		return nil, conflicts, nil
	}
	msg := fmt.Sprintf("Merge change request %s: %s", req.ID, req.Title)
	commit, err := repo.CommitMergeTree(tree, []string{baseTip, head}, msg, req.Author)
	if err != nil {
		return nil, nil, err
	}

	// Publish with a compare-and-swap against the value we read. A lost race means
	// somebody published the same landing first, which is the good outcome; read
	// their commit rather than overwriting it.
	ok, err := repo.UpdateRefCAS(ref, commit, existing)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		tip, err := repo.RevParseRaw(ref)
		if err != nil {
			return nil, nil, err
		}
		if tip == "" {
			return nil, nil, fmt.Errorf("the combined result %s vanished while it was being published", ref)
		}
		valid, err := validCandidate(repo, tip, baseTip, head)
		if err != nil {
			return nil, nil, err
		}
		if !valid {
			return nil, nil, fmt.Errorf("the combined result %s changed to a commit that does not merge these two tips", ref)
		}
		commit = tip
	}
	return &Candidate{Ref: ref, SHA: commit, BaseTip: baseTip, Head: head}, nil, nil
}

// LookupCandidate reads the combined result for req against the current base and
// head without writing anything. It is the pre-receive hook's version: a hook may
// not publish a ref before the push it is deciding has been accepted.
func LookupCandidate(repo *git.Repo, req *metadata.Request) (*Candidate, bool, error) {
	if repo == nil || req == nil {
		return nil, false, nil
	}
	baseTip, err := repo.RevParse("refs/heads/" + req.Base)
	if err != nil {
		return nil, false, err
	}
	head, err := repo.RevParse(req.Head)
	if err != nil {
		return nil, false, err
	}
	if baseTip == "" || head == "" {
		return nil, false, nil
	}
	return LookupCandidateAt(repo, req, baseTip, head)
}

// LookupCandidateAt is LookupCandidate for a caller that already resolved the two
// tips.
func LookupCandidateAt(repo *git.Repo, req *metadata.Request, baseTip, head string) (*Candidate, bool, error) {
	ref := CandidateRef(req, baseTip, head)
	sha, err := repo.RevParseRaw(ref)
	if err != nil {
		return nil, false, err
	}
	if sha == "" {
		return nil, false, nil
	}
	ok, err := validCandidate(repo, sha, baseTip, head)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, nil
	}
	return &Candidate{Ref: ref, SHA: sha, BaseTip: baseTip, Head: head}, true, nil
}

// validCandidate reports whether sha is the commit this landing should have: two
// parents in base-then-head order, and the tree a clean merge of those parents
// produces. The tree check is what makes a stale ref, or a ref somebody rewrote,
// unusable instead of silently trusted.
func validCandidate(repo *git.Repo, sha, baseTip, head string) (bool, error) {
	parents, err := repo.CommitParents(sha)
	if err != nil {
		return false, err
	}
	if len(parents) != 2 || parents[0] != baseTip || parents[1] != head {
		return false, nil
	}
	expected, conflicts, err := repo.MergeTree(baseTip, head)
	if err != nil {
		return false, err
	}
	if len(conflicts) > 0 {
		return false, nil
	}
	actual, err := repo.TreeOf(sha)
	if err != nil {
		return false, err
	}
	return actual == expected, nil
}

// CandidateRefs lists the published combined results for one request. The caller
// decides which is current by asking CandidateRef for today's two tips.
func CandidateRefs(repo *git.Repo, requestID string) (map[string]string, error) {
	refs, err := repo.ListRefs(CandidateRoot)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for ref, sha := range refs {
		if strings.Contains(ref, "/"+requestID+"/") {
			out[ref] = sha
		}
	}
	return out, nil
}
