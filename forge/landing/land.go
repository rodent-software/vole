package landing

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/format"
	"github.com/rodent-software/vole/metadata"
)

// Result describes one landing.
type Result struct {
	Request *metadata.Request
	// Base is the branch written, NewTip is the commit now on it and OldTip is what
	// it replaced. They differ from the request's head when the landing needed a
	// merge commit.
	Base   string
	OldTip string
	NewTip string
	// Approval is the request and approvers that authorised the landing. It is nil
	// when the landing needed no approval (an unprotected branch, or an admin).
	Approval *metadata.Merge
	// FastForward is true when NewTip is the reviewed head itself, which is the
	// usual case: nothing new was written, so the commit that passed CI is the
	// commit that landed.
	FastForward bool
	// MergeCommit is true when a two-parent commit of the base tip and the reviewed
	// head was written, which is the only other shape the gate accepts.
	MergeCommit bool
	// AlreadyLanded is true when the head was already in the base branch: a retry of
	// a landing whose metadata write failed, or a request that was landed by pushing
	// the branch before this command existed.
	AlreadyLanded bool
}

// ErrLandedUnmarked is returned when the branch moved but the request could not be
// marked merged. The landing stands — refusing it now would be a lie — so the error
// carries the commit that landed and the caller is expected to report it and let a
// retry finish the marking.
type ErrLandedUnmarked struct {
	NewTip string
	Err    error
}

func (e *ErrLandedUnmarked) Error() string {
	return fmt.Sprintf("landed %s, but could not mark the change request merged: %v",
		format.SHA(e.NewTip), e.Err)
}
func (e *ErrLandedUnmarked) Unwrap() error { return e.Err }

// attempts bounds the retry loop around a ref that keeps moving. A landing is
// cheap to recompute, so a couple of tries turn a race into a success instead of
// an error the caller has to explain.
const attempts = 3

// Land merges an open change request into its base branch and records that it
// happened.
//
// It moves the ref itself, so it does not run the pre-receive hook; g.Check is the
// same gate the hook would have applied, asked in the same terms and answered in the
// same words. A landing that the hook would refuse is refused here.
//
// The ref moves before the request is marked merged. If the process dies between
// the two, the branch is correct and the request still looks open; running the same
// command again finds the head already in the base and only writes the mark.
func Land(g Gate, id, actor string, now time.Time) (*Result, error) {
	var lastRace error
	for attempt := 0; attempt < attempts; attempt++ {
		res, done, err := landOnce(g, id, actor, now)
		if err != nil {
			return res, err
		}
		if done {
			return res, nil
		}
		lastRace = fmt.Errorf("%s moved while this landing was being prepared; try again", res.Base)
	}
	return nil, lastRace
}

// landOnce is one attempt. done is false only when the compare-and-swap lost a race
// with another writer.
func landOnce(g Gate, id, actor string, now time.Time) (*Result, bool, error) {
	if g.Repo == nil {
		return nil, false, errors.New("no repository to land in")
	}
	req, err := metadata.GetRequest(g.Repo, id)
	if err != nil {
		return nil, false, err
	}
	branch := req.Base
	ref := g.Ref(branch)
	oldTip, err := g.Repo.RevParse(ref)
	if err != nil {
		return nil, false, err
	}
	if oldTip == "" {
		return nil, false, fmt.Errorf("%s does not exist, so there is nothing to land into", ref)
	}
	if req.Head == "" {
		return nil, false, fmt.Errorf("change request %s names no head commit", id)
	}
	head, err := g.Repo.RevParse(req.Head)
	if err != nil {
		return nil, false, err
	}
	if head == "" {
		return nil, false, fmt.Errorf(
			"change request %s names head %s, which is not in this repository; push the branch again",
			id, format.SHA(req.Head))
	}
	res := &Result{Request: req, Base: branch, OldTip: oldTip, NewTip: head}
	if req.State == "closed" {
		return res, false, fmt.Errorf("change request %s is closed; reopen it before merging", id)
	}

	// Already in the base branch: nothing to merge, only the record to write. This is
	// the retry path after the branch moved and the mark did not, and the path for a
	// request whose branch was landed by a push.
	if landed, err := g.Repo.IsAncestor(head, oldTip); err != nil {
		return res, false, err
	} else if landed {
		res.AlreadyLanded = true
		res.NewTip = oldTip
		if req.State == "merged" && req.MergedHead != "" {
			return res, true, nil
		}
		if err := marked(g, id, head, actor, now); err != nil {
			return res, false, &ErrLandedUnmarked{NewTip: oldTip, Err: err}
		}
		return res, true, nil
	}

	// Fast-forward when the base is an ancestor of the reviewed head: the commit that
	// passed CI is then exactly the commit that lands, which is the property worth
	// keeping. Otherwise a two-parent merge commit, the only other shape the gate
	// accepts, so the reviewed head is still one of its parents.
	ff, err := g.Repo.IsAncestor(oldTip, head)
	if err != nil {
		return res, false, err
	}
	newTip := head
	if ff {
		res.FastForward = true
	} else {
		tree, conflicts, err := g.Repo.MergeTree(oldTip, head)
		if err != nil {
			return res, false, err
		}
		if len(conflicts) > 0 {
			return res, false, fmt.Errorf(
				"%s does not merge into %s: %s conflict. Resolve it on the branch and push again",
				format.SHA(head), branch, strings.Join(conflicts, ", "))
		}
		commit, err := g.Repo.CommitMergeTree(tree, []string{oldTip, head},
			fmt.Sprintf("Merge change request %s: %s", req.ID, req.Title), actor)
		if err != nil {
			return res, false, err
		}
		newTip = commit
		res.MergeCommit = true
	}
	res.NewTip = newTip

	// The same question the hook would have asked of a push of this commit.
	merge, err := g.Check(branch, newTip, oldTip)
	if err != nil {
		return res, false, err
	}
	res.Approval = merge

	ok, err := g.Repo.UpdateRefCAS(ref, newTip, oldTip)
	if err != nil {
		return res, false, err
	}
	if !ok {
		return res, false, nil // another writer won; the caller retries
	}
	if g.Audit != nil {
		if merge != nil {
			g.Audit(fmt.Sprintf("merge %s via request %s (head %s) approved by %s",
				ref, merge.Request.ID, format.SHA(merge.Request.Head), strings.Join(merge.Approvers, ",")))
		} else {
			g.Audit(fmt.Sprintf("merge %s by %s (head %s)", ref, actor, format.SHA(newTip)))
		}
	}
	if err := marked(g, id, newTip, actor, now); err != nil {
		return res, false, &ErrLandedUnmarked{NewTip: newTip, Err: err}
	}
	return res, true, nil
}

// marked writes the merged state and turns a validation problem into an error, so a
// landing never leaves a request file the metadata reader would refuse.
func marked(g Gate, id, head, actor string, now time.Time) error {
	if _, _, err := metadata.MarkMerged(g.Repo, id, head, actor, now); err != nil {
		return err
	}
	if problems := metadata.ValidateRequests(g.Repo, metadata.Ref); len(problems) > 0 {
		return fmt.Errorf("the request tree is invalid after marking it merged: %s", strings.Join(problems, "; "))
	}
	return nil
}
