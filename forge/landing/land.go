package landing

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/format"
	"github.com/rodent-software/vole/metadata"
)

// Plan is what a landing would do, worked out without moving anything.
//
// It exists so that the code which draws a merge control and the code which performs
// a merge cannot disagree: a page that offers "Merge" for a change that conflicts is
// the same bug as a button that hides a landing that would have worked, and both come
// from asking a different question in each place. Plan is the answer to the one
// question, and Land is the act of carrying it out.
//
// It is not entirely free of side effects: a non-fast-forward landing needs a merge
// commit before the gate can be asked (the approval matches a commit whose parents
// are the base tip and the approved head), so Plan writes one unreferenced commit
// object. Nothing visible changes, and an object nobody points at is collected.
type Plan struct {
	Request *metadata.Request
	// Base is the branch that would move, OldTip what it is now, and Head the commit
	// under review.
	Base   string
	OldTip string
	Head   string
	// NewTip is the commit that would land: Head for a fast-forward, a merge commit
	// otherwise. Empty when the plan cannot land.
	NewTip      string
	FastForward bool
	MergeCommit bool
	// AlreadyLanded is true when Head is already in OldTip: there is no ref to move,
	// only the record to write. It is what a retry finds after a landing whose
	// metadata write failed, and what a request landed by a push looks like.
	AlreadyLanded bool
	// Conflicts names the paths that conflict. A non-empty slice means the plan cannot
	// land, and NewTip is empty. It is a reported outcome rather than an error so a
	// page can style the paths instead of printing a sentence.
	Conflicts []string
	// Approval is the request and approvers that authorise the landing, nil when the
	// branch needs no approval (unprotected, or the actor is an admin).
	Approval *metadata.Merge
	// ClosedIssues is filled in by Land: the issues the request linked were closed in
	// the same commit that marked it merged.
	ClosedIssues []string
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
// happened: Plan, then the ref move, then the mark.
//
// It moves the ref itself, so it does not run the pre-receive hook; Plan is the same
// gate the hook would have applied, asked in the same terms and answered in the same
// words. A landing the hook would refuse is refused here.
//
// The ref moves before the request is marked merged. If the process dies between the
// two, the branch is correct and the request still looks open; running the same
// command again finds the head already in the base and only writes the mark.
func Land(g Gate, id, actor string, now time.Time) (*Plan, error) {
	var lastRace error
	for attempt := 0; attempt < attempts; attempt++ {
		plan, err := Prepare(g, id, actor, now)
		if err != nil {
			return plan, err
		}
		if len(plan.Conflicts) > 0 {
			return plan, fmt.Errorf(
				"%s does not merge into %s: %s conflict. Resolve it on the branch and push again",
				format.SHA(plan.Head), plan.Base, strings.Join(plan.Conflicts, ", "))
		}
		if plan.AlreadyLanded {
			if plan.Request.State == "merged" && plan.Request.MergedHead != "" {
				return plan, nil
			}
			// The base already contains the head, so there is no "before" left to
			// name: plan.OldTip is the moved tip, not the one the landing started
			// from. Marking without a base keeps the record honest.
			closed, err := marked(g, id, "", plan.Head, plan.Head, actor, now)
			if err != nil {
				return plan, &ErrLandedUnmarked{NewTip: plan.OldTip, Err: err}
			}
			plan.ClosedIssues = closed
			return plan, nil
		}
		ok, err := g.Repo.UpdateRefCAS(g.Ref(plan.Base), plan.NewTip, plan.OldTip)
		if err != nil {
			return plan, err
		}
		if !ok {
			lastRace = fmt.Errorf("%s moved while this landing was being prepared; try again", plan.Base)
			continue // another writer won; recompute against the new tip
		}
		if g.Audit != nil {
			if plan.Approval != nil {
				g.Audit("merge", actor, g.Name, fmt.Sprintf("%s via request %s (head %s) approved by %s",
					g.Ref(plan.Base), plan.Approval.Request.ID,
					format.SHA(plan.Approval.Request.Head), strings.Join(plan.Approval.Approvers, ",")))
			} else {
				g.Audit("merge", actor, g.Name,
					fmt.Sprintf("%s (head %s)", g.Ref(plan.Base), format.SHA(plan.NewTip)))
			}
		}
		closed, err := marked(g, id, plan.OldTip, plan.NewTip, plan.Head, actor, now)
		if err != nil {
			return plan, &ErrLandedUnmarked{NewTip: plan.NewTip, Err: err}
		}
		plan.ClosedIssues = closed
		return plan, nil
	}
	return nil, lastRace
}

// Prepare works out what landing this request would do, and refuses the same things
// Land refuses. It is what a page asks before it offers a merge control, and what Land
// asks before it moves anything, so the two cannot disagree.
func Prepare(g Gate, id, actor string, now time.Time) (*Plan, error) {
	if g.Repo == nil {
		return nil, errors.New("no repository to land in")
	}
	req, err := metadata.GetRequest(g.Repo, id)
	if err != nil {
		return nil, err
	}
	branch := req.Base
	oldTip, err := g.Repo.RevParse(g.Ref(branch))
	if err != nil {
		return nil, err
	}
	if oldTip == "" {
		return nil, fmt.Errorf("%s does not exist, so there is nothing to land into", g.Ref(branch))
	}
	if req.Head == "" {
		return nil, fmt.Errorf("change request %s names no head commit", id)
	}
	head, err := g.Repo.RevParse(req.Head)
	if err != nil {
		return nil, err
	}
	if head == "" {
		return nil, fmt.Errorf(
			"change request %s names head %s, which is not in this repository; push the branch again",
			id, format.SHA(req.Head))
	}
	plan := &Plan{Request: req, Base: branch, OldTip: oldTip, Head: head, NewTip: head}
	if req.State == "closed" {
		return plan, fmt.Errorf("change request %s is closed; reopen it before merging", id)
	}

	// Already in the base branch: nothing to merge, only the record to write.
	if landed, err := g.Repo.IsAncestor(head, oldTip); err != nil {
		return plan, err
	} else if landed {
		plan.AlreadyLanded = true
		plan.NewTip = oldTip
		return plan, nil
	}

	ff, err := g.Repo.IsAncestor(oldTip, head)
	if err != nil {
		return plan, err
	}
	if ff {
		// The commit that passed CI is the commit that lands.
		plan.FastForward = true
	} else {
		tree, conflicts, err := g.Repo.MergeTree(oldTip, head)
		if err != nil {
			return plan, err
		}
		if len(conflicts) > 0 {
			plan.Conflicts = conflicts
			plan.NewTip = ""
			return plan, nil
		}
		commit, err := g.Repo.CommitMergeTree(tree, []string{oldTip, head},
			fmt.Sprintf("Merge change request %s: %s", req.ID, req.Title), actor)
		if err != nil {
			return plan, err
		}
		plan.MergeCommit = true
		plan.NewTip = commit
	}

	// The same question the hook would have asked of a push of this commit.
	merge, err := g.Check(branch, plan.NewTip, oldTip)
	if err != nil {
		plan.NewTip = ""
		return plan, err
	}
	plan.Approval = merge
	return plan, nil
}

// marked writes the merged state and turns a validation problem into an error, so a
// landing never leaves a request file the metadata reader would refuse. The base tip
// is what the branch pointed at before it moved: it is the only record of what the
// merge changed once the head is in the base. reviewedHead is the commit the
// approvals named, which is frozen into head because the followed branch may have
// moved after the landing was prepared.
func marked(g Gate, id, baseTip, head, reviewedHead, actor string, now time.Time) ([]string, error) {
	_, closed, err := metadata.MarkMerged(g.Repo, id, baseTip, head, reviewedHead, actor, now)
	if err != nil {
		return nil, err
	}
	if problems := metadata.ValidateRequests(g.Repo, metadata.Ref); len(problems) > 0 {
		return nil, fmt.Errorf("the request tree is invalid after marking it merged: %s", strings.Join(problems, "; "))
	}
	if problems := metadata.ValidateIssues(g.Repo, metadata.Ref); len(problems) > 0 {
		return nil, fmt.Errorf("the issue tree is invalid after closing the linked issues: %s", strings.Join(problems, "; "))
	}
	return closed, nil
}
