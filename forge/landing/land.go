package landing

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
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
	// NewTip is the commit that would land: Head for a fast-forward, the published
	// combined result otherwise. Empty when the plan cannot land.
	NewTip      string
	FastForward bool
	MergeCommit bool
	// CandidateRef is the server-only ref holding NewTip when a merge is needed.
	// Empty for a fast-forward, which lands the head itself.
	CandidateRef string
	// Blocked is why the approval half of the gate would refuse this landing. It is
	// reported rather than returned as an error so the page can show the combined
	// result even before approvals arrive.
	Blocked string
	// Gaps are the required jobs that have not passed for NewTip. A plan with gaps
	// is still useful: it says what CI is doing, not that the request is invalid.
	Gaps []string
	// Pending is true when every gap is a wait (queued or running) rather than a
	// failure. It is what the page uses to offer "Merge when ready" instead of
	// reporting a red result.
	Pending bool
	// Checks is true when a workflow applies to the landing tree. It separates
	// "every required job passed" from "no workflow applies", which need different
	// words on a page and in `change show`.
	Checks bool
	// Ready is true when Land would move the ref now: approvals satisfied (or not
	// required) and every required job green for the commit that lands.
	Ready bool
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
	// PathRules are the path-scoped merge policy rules that matched this change and
	// whether the request's current approvals satisfy them. Empty when the branch is
	// unprotected, the actor is an admin, or no rule matched a changed path.
	PathRules []PathRequirement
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
		if plan.Blocked != "" {
			return plan, errors.New(plan.Blocked)
		}
		if len(plan.Gaps) > 0 {
			return plan, fmt.Errorf("checks have not passed for %s:\n    %s",
				format.SHA(plan.NewTip), strings.Join(plan.Gaps, "\n    "))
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
				detail := fmt.Sprintf("%s via request %s (head %s) approved by %s",
					g.Ref(plan.Base), plan.Approval.Request.ID,
					format.SHA(plan.Approval.Request.Head), strings.Join(plan.Approval.Approvers, ","))
				if len(plan.Approval.PathRules) > 0 {
					detail += " under path rules " + strings.Join(plan.Approval.PathRules, ",")
				}
				g.Audit("merge", actor, g.Name, detail)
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
		// There is nothing left to test: the commit is in the branch. Land only has
		// the record to write, and a caller that armed a merge must not wait forever.
		plan.Ready = true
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
		// Publish the combined result before asking about it: the gate reads the
		// candidate ref, and the runner needs the ref to fetch the commit. A
		// conflict is a refusal, not a resolution; the branch has to change.
		cand, conflicts, err := EnsureCandidate(g.Repo, req, oldTip, head)
		if err != nil {
			return plan, err
		}
		if len(conflicts) > 0 {
			plan.Conflicts = conflicts
			plan.NewTip = ""
			return plan, nil
		}
		plan.MergeCommit = true
		plan.NewTip = cand.SHA
		plan.CandidateRef = cand.Ref
	}

	// The approval half of the gate is asked separately from the checks so the page
	// can show "testing the combined result" instead of treating a queued run as a
	// refusal.
	needsApproval := g.RequiresApprovals(branch) && !g.Admin()
	if needsApproval && g.ACL != nil {
		var blocks []string
		if refusal := changesRequestedRefusal(req); refusal != "" {
			blocks = append(blocks, refusal)
		}
		if g.ACL.RequiresResolvedFindings() {
			if refusal := openFindingsRefusal(req); refusal != "" {
				blocks = append(blocks, refusal)
			}
		}
		plan.Blocked = strings.Join(blocks, "; ")
	}
	if needsApproval {
		pathRules, err := g.PathRequirements(req, plan.NewTip, oldTip)
		if err != nil {
			return plan, err
		}
		plan.PathRules = pathRules
		merge, refusal, err := g.Approve(branch, plan.NewTip, oldTip)
		if err != nil {
			return plan, err
		}
		plan.Approval = merge
		if refusal != "" {
			if plan.Blocked != "" {
				plan.Blocked += "; " + refusal
			} else {
				plan.Blocked = refusal
			}
		}
	}
	// The commit whose checks count is the one that lands: the candidate for a
	// merge, the head for a fast-forward. Even an unapproved request gets this, so
	// the page can show the combined result before anybody approves.
	if needsApproval && g.ACL.RequiresChecks() {
		plan.Checks, err = HasRequiredChecks(g.Repo, plan.NewTip, branch)
		if err != nil {
			return plan, err
		}
		if plan.Checks {
			gaps, pending, err := g.CheckSummary(plan.NewTip, branch)
			if err != nil {
				return plan, err
			}
			plan.Gaps = gaps
			plan.Pending = pending
		}
	}
	plan.Ready = len(plan.Conflicts) == 0 && plan.Blocked == "" && len(plan.Gaps) == 0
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
