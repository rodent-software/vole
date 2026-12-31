// Package landing answers one question, "may this commit land on this branch, and
// where does it go?", for both callers that can move a branch: the pre-receive hook
// and the server's own merge operation.
//
// It exists because those two callers must not disagree. The hook is the gate a
// push meets; a merge performed inside the server moves the ref without running the
// hook at all, so if the rule lived only in the hook, the merge button would be the
// easiest way to land an unapproved change. One function, called twice, is the whole
// design.
package landing

import (
	"errors"
	"fmt"
	"strings"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

// Gate is what one check needs to know: which repository, whose turn it is, and
// what the rules are. It is the same struct for a push and for a merge.
type Gate struct {
	// Repo is the repository the commit lands in.
	Repo *git.Repo
	// Name is the repository's name, which is the key the run queue files results
	// under.
	Name string
	// Runs returns the run queue. Nil, or a nil store, means this instance has no
	// queue, which only matters when a workflow requires a check. It is a function
	// rather than a path because the two callers hold the queue differently: the
	// pre-receive hook is a separate process that must open it, and the server
	// already has it open. Neither is closed here — the caller owns it.
	Runs func() (*runs.Store, error)
	// ACL holds the approvals and checks settings for the repository.
	ACL *access.ACL
	// Images resolves cross-repository image-file references when the gate asks
	// whether a required job ran. A nil resolver leaves remote references
	// unresolved, matching ci.At; production callers wire the public-only resolver
	// so a job skipped at queue time produces a non-wait gap naming the image error
	// instead of waiting forever for a run that will never exist.
	Images ci.ImageResolver
	// Audit records one landing. It is called after the ref has moved, because the
	// landing is the event; the four fields are the action, the account, the
	// repository and the detail, matching internal/audit. Nil means the caller
	// records it another way.
	Audit func(action, actor, subject, detail string)
	// Actor is the account landing the change, and Role is what the ACL says about
	// it. The two are passed rather than looked up because the hook already resolved
	// them for this push, and the name it resolved is the one the key owns.
	Actor string
	Role  access.Role
}

// Ref is the protected ref a landing writes.
func (g Gate) Ref(branch string) string { return "refs/heads/" + branch }

// Admin reports whether this actor keeps the bypass the hook has always had: an
// admin may move a protected branch directly, and the caller records that it
// happened.
func (g Gate) Admin() bool { return g.Role.AtLeast(access.Admin) }

// RequiresApprovals reports whether this branch is review-gated at all. An
// unprotected branch is not: push access was the only rule, and inventing a review
// requirement for it here would refuse landings the hook accepts.
func (g Gate) RequiresApprovals(branch string) bool {
	return g.ACL != nil && g.ACL.IsProtected(g.Ref(branch))
}

// Check decides whether newTip may land on branch, replacing oldTip. It returns the
// request that authorised the landing when one did.
//
// The three answers, which the callers word for their own audience:
//
//	(nil, nil)      the landing needs no approval: unprotected branch, or an admin
//	(merge, nil)    an approved request whose head is exactly this commit
//	(nil, err)      refused, and err says why
func (g Gate) Check(branch, newTip, oldTip string) (*metadata.Merge, error) {
	if g.ACL == nil {
		return nil, fmt.Errorf("no access rules for this repository, refusing the landing")
	}
	if !g.RequiresApprovals(branch) {
		return nil, nil
	}
	if g.Admin() {
		return nil, nil
	}
	m, refusal, err := g.Approve(branch, newTip, oldTip)
	if err != nil {
		var mismatch *metadata.TreeMismatchError
		if errors.As(err, &mismatch) {
			return nil, fmt.Errorf("%s: %w", g.Ref(branch), err)
		}
		return nil, fmt.Errorf("cannot evaluate approvals, refusing the landing: %w", err)
	}
	if m == nil {
		return nil, errors.New(refusal)
	}
	if refusal := changesRequestedRefusal(m.Request); refusal != "" {
		return nil, errors.New(refusal)
	}
	if g.ACL.RequiresResolvedFindings() {
		if refusal := openFindingsRefusal(m.Request); refusal != "" {
			return nil, errors.New(refusal)
		}
	}
	// Approvals say a person read the change; checks say it works. Both are required
	// unless the repository turns checks off. For a merge landing the checks are the
	// ones for the combined result, not for the reviewed head alone: the tree that
	// lands is the tree that has to pass.
	if g.ACL.RequiresChecks() {
		// A repository with no workflows owes no checks, and a merge of two commits
		// with none cannot acquire one. Ask both sides before demanding a candidate:
		// publishing one just to discover there is nothing to run would make an
		// ordinary merge push wait on a job that will never exist.
		headHas, err := HasRequiredChecks(g.Repo, m.Request.Head, branch)
		if err != nil {
			return nil, fmt.Errorf("cannot verify required checks: %w", err)
		}
		baseHas, err := HasRequiredChecks(g.Repo, oldTip, branch)
		if err != nil {
			return nil, fmt.Errorf("cannot verify required checks: %w", err)
		}
		if !headHas && !baseHas {
			return m, nil
		}
		tested, err := g.testedCommit(m.Request, newTip)
		if err != nil {
			return nil, err
		}
		gaps, err := g.CheckGaps(tested, branch)
		if err != nil {
			return nil, fmt.Errorf("cannot verify required checks: %w", err)
		}
		if len(gaps) > 0 {
			return nil, fmt.Errorf("checks have not passed for %s:\n    %s",
				format.SHA(tested), strings.Join(gaps, "\n    "))
		}
	}
	return m, nil
}

// Approve answers the approval half of the gate: which request authorises this
// landing, or why none does. It is separate from Check so a plan can show the
// combined result even while approvals are still missing.
func (g Gate) Approve(branch, newTip, oldTip string) (*metadata.Merge, string, error) {
	reqs, err := metadata.LoadRequests(g.Repo, metadata.Ref)
	if err != nil {
		return nil, "", fmt.Errorf("cannot read change requests: %w", err)
	}
	required := g.ACL.RequiredApprovals()
	if required <= 0 {
		return nil, fmt.Sprintf(
			"%s is protected and this repository requires approvals_required=0, so only admins may land it (role: %s)",
			g.Ref(branch), g.Role), nil
	}
	m, err := metadata.FindApprovedMatch(g.Repo, reqs, metadata.ApprovalRequirement{
		Branch: branch, NewTip: newTip, OldTip: oldTip, Required: required,
		// The same rule the page counts with: an approval counts only while its
		// author is an active account that still maintains the repository.
		Eligible: g.ACL.EligibleApprover,
	})
	if err != nil {
		return nil, "", err
	}
	if m == nil {
		return nil, fmt.Sprintf(
			"%s is protected: %s needs %d %s on an open change request whose head is exactly %s. "+
				"Add changes/<ulid>/change.md with base=%q and head=%s, then have an approver commit approvals/<their-name>.md naming that same head.",
			g.Ref(branch), g.Actor, required, pluralNoun(required, "approval", "approvals"), format.SHA(newTip), branch, format.SHA(newTip)), nil
	}
	// Path rules are additional gates on the change that lands. They never replace
	// the global approval count, and every matching rule must be satisfied.
	pathReqs, err := g.PathRequirements(m.Request, newTip, oldTip)
	if err != nil {
		return nil, "", fmt.Errorf("cannot evaluate path policy: %w", err)
	}
	if refusal := pathRefusal(pathReqs); refusal != "" {
		return nil, refusal, nil
	}
	m.PathRules = pathRulePatterns(pathReqs)
	return m, "", nil
}

// changesRequestedRefusal reports reviewers whose latest decision on the
// current target requests changes. A later approved or dismissed review from the
// same reviewer clears it.
func changesRequestedRefusal(req *metadata.Request) string {
	reviews := req.ActiveChangesRequested()
	if len(reviews) == 0 {
		return ""
	}
	authors := make([]string, 0, len(reviews))
	for _, rv := range reviews {
		authors = append(authors, rv.Author)
	}
	shown := authors
	if len(shown) > 5 {
		shown = shown[:5]
	}
	names := strings.Join(shown, ", ")
	if len(authors) > len(shown) {
		names += fmt.Sprintf(" and %d more", len(authors)-len(shown))
	}
	return fmt.Sprintf("change request %s has changes requested by %s; address them and submit a new review before merging",
		req.ID, names)
}

// openFindingsRefusal reports the open review threads that still block a landing.
// Unanchored discussion comments do not block.
func openFindingsRefusal(req *metadata.Request) string {
	open := req.OpenReviewThreads()
	if len(open) == 0 {
		return ""
	}
	shown := open
	if len(shown) > 5 {
		shown = shown[:5]
	}
	ids := strings.Join(shown, ", ")
	if len(open) > len(shown) {
		ids += fmt.Sprintf(" and %d more", len(open)-len(shown))
	}
	return fmt.Sprintf("change request %s has %d unresolved review %s (%s); resolve them before merging",
		req.ID, len(open), pluralNoun(len(open), "thread", "threads"), ids)
}

// testedCommit names the commit whose checks decide this landing. A fast-forward
// lands the reviewed head, so that is the commit. A merge lands a tree that only
// exists in the published candidate, so the candidate is the commit whose results
// count; without one the combined result has not been tested.
func (g Gate) testedCommit(req *metadata.Request, newTip string) (string, error) {
	if newTip == req.Head {
		return req.Head, nil
	}
	c, ok, err := LookupCandidate(g.Repo, req)
	if err != nil {
		return "", fmt.Errorf("cannot read the combined result for change request %s: %w", req.ID, err)
	}
	if !ok {
		return "", fmt.Errorf(
			"the combined result for %s and %s has not been tested yet; Vole tests it automatically, then retry",
			req.Base, format.SHA(req.Head))
	}
	return c.SHA, nil
}

// HasRequiredChecks reports whether any workflow at sha applies to branch. It runs
// before the candidate is required: a merge of two commits with no workflows owes
// no combined result.
func HasRequiredChecks(repo *git.Repo, sha, branch string) (bool, error) {
	wfs, problems := ci.At(repo, sha)
	if len(problems) > 0 {
		return false, fmt.Errorf("cannot read the workflows at %s: %s", format.SHA(sha), strings.Join(problems, "; "))
	}
	for _, wf := range wfs {
		if wf.Applies(branch) {
			return true, nil
		}
	}
	return false, nil
}

// CheckGaps reports which required CI jobs have not passed for a commit.
//
// A green run only counts when the host has allowed the account that reported it: a
// required check is a claim about a commit, and without that rule any writer could
// satisfy it by running CI on their own machine and saying it passed.
func (g Gate) CheckGaps(sha, branch string) ([]string, error) {
	gaps, _, err := g.CheckSummary(sha, branch)
	return gaps, err
}

// CheckSummary is CheckGaps plus whether every gap is a wait. The page uses the
// second answer to tell "testing" from "failed": a queued run is not a reason to
// give up, a red or unattributable run is.
func (g Gate) CheckSummary(sha, branch string) ([]string, bool, error) {
	var wfs []*ci.Workflow
	var problems []string
	if g.Images != nil {
		wfs, problems = ci.AtWithResolver(g.Repo, sha, g.Images)
	} else {
		wfs, problems = ci.At(g.Repo, sha)
	}
	if len(problems) > 0 {
		return nil, false, fmt.Errorf("cannot read the workflows at %s: %s", format.SHA(sha), strings.Join(problems, "; "))
	}
	var required []*ci.Workflow
	for _, wf := range wfs {
		if wf.Applies(branch) {
			required = append(required, wf)
		}
	}
	if len(required) == 0 {
		return nil, false, nil // nothing to run, so nothing to wait for
	}
	if g.Runs == nil {
		return nil, false, fmt.Errorf("this repository has workflows but no queue is configured, so required checks can never pass")
	}
	store, err := g.Runs()
	if err != nil {
		return nil, false, fmt.Errorf("cannot open the run queue: %w", err)
	}
	if store == nil {
		return nil, false, fmt.Errorf("this repository has workflows but no queue is configured, so required checks can never pass")
	}

	results, err := store.ForSHA(g.Name, sha)
	if err != nil {
		return nil, false, fmt.Errorf("cannot read run results: %w", err)
	}
	skips, err := store.Skips(g.Name, sha)
	if err != nil {
		return nil, false, fmt.Errorf("cannot read skipped jobs: %w", err)
	}

	var gaps []string
	pending := true
	add := func(problem string, wait bool) {
		gaps = append(gaps, problem)
		if !wait {
			pending = false
		}
	}
	for _, wf := range required {
		for _, job := range wf.Jobs {
			run := results[runs.Key(wf.Path, job.ID)]
			if run == nil && job.SkipError() != "" {
				what := "its image reference could not be resolved"
				if job.DefinitionError != "" {
					what = "its shared job definition could not be resolved"
				}
				add(fmt.Sprintf("%s: job %q was skipped for %s because %s: %s",
					wf.Path, job.ID, format.SHA(sha), what, job.SkipError()), false)
				continue
			}
			if run == nil {
				if reason, ok := skips[runs.Key(wf.Path, job.ID)]; ok {
					add(fmt.Sprintf("%s: job %q was skipped for %s: %s",
						wf.Path, job.ID, format.SHA(sha), reason), false)
					continue
				}
			}
			if problem, wait, gap := checkGap(wf, job, sha, run); gap {
				add(problem, wait)
				continue
			}
			// The result has to be attributable to somebody the host allowed, or it
			// is a green light from a party with nothing at stake in this branch.
			att, err := store.Attestation(run.ID)
			if err != nil {
				return nil, false, fmt.Errorf("cannot read who reported the run for %s: %w", format.SHA(sha), err)
			}
			switch {
			case att == nil:
				add(fmt.Sprintf(
					"%s: job %q passed for %s but the result is unsigned, so it cannot count as a check; "+
						"re-run it with a current `vole runner`", wf.Path, job.ID, format.SHA(sha)), false)
			case !g.ACL.CanReport(att.Signer):
				add(fmt.Sprintf(
					"%s: job %q passed for %s, but %s reported it and is not a runner for this "+
						"repository (%s) — so the result is recorded and does not count. "+
						"An admin can grant the runner role with `vole admin acl set-role %s %s runner`, "+
						"or a permitted runner can run the job",
					wf.Path, job.ID, format.SHA(sha), att.Signer,
					RunnerSummary(g.ACL), g.Name, att.Signer), false)
			}
		}
	}
	return gaps, len(gaps) > 0 && pending, nil
}

// checkGap is what one job's newest run means for a landing: why it is not
// satisfied, and whether that reason is a wait. Success returns no gap, and the
// caller then asks who reported it, which is the one question a status cannot answer.
//
// A setup failure is a wait rather than a refusal: the job never ran, so the commit is
// not what failed, and a required check must not red it. The run page says which
// machine stopped it and why, and a rerun is one command away.
func checkGap(wf *ci.Workflow, job ci.Job, sha string, run *runs.Run) (problem string, wait, gap bool) {
	switch {
	case run == nil:
		return fmt.Sprintf(
			"%s: job %q has no run for %s — push the branch and let CI run on it "+
				"(this job filters on [%s]; a commit tested only on other branches has no result here)",
			wf.Path, job.ID, format.SHA(sha), strings.Join(wf.Branches, " ")), true, true
	case run.Status == runs.StatusFailed:
		return fmt.Sprintf("%s: job %q failed for %s (exit %d)",
			wf.Path, job.ID, format.SHA(sha), run.ExitCode), false, true
	case run.Status == runs.StatusCanceled:
		return fmt.Sprintf("%s: job %q was canceled for %s",
			wf.Path, job.ID, format.SHA(sha)), false, true
	case run.Status == runs.StatusError:
		return fmt.Sprintf(
			"%s: job %q could not run for %s (%s); the job never started, so nothing was "+
				"tested. Re-run it with `vole run rerun %s` once the machine can build",
			wf.Path, job.ID, format.SHA(sha), failureReason(run), run.ID), true, true
	case run.Status != runs.StatusSuccess:
		return fmt.Sprintf("%s: job %q is %s for %s; wait for it to finish",
			wf.Path, job.ID, run.Status, format.SHA(sha)), true, true
	}
	return "", false, false
}

// failureReason is the runner's own words for a run that never started, or a
// sentence saying it left none. It is one line by construction, so it fits a gap.
func failureReason(run *runs.Run) string {
	if run.FailureMessage != "" {
		return run.FailureMessage
	}
	return "the runner recorded no reason"
}

// RunnerSummary names the accounts that already hold the runner role, plus the
// implicit ones, for a refusal message. An operator reading it needs to know who
// already counts before granting the role to somebody else.
func RunnerSummary(a *access.ACL) string {
	var named []string
	for _, p := range a.Principals() {
		if a.RepositoryRoleFor(p) == access.Runner {
			named = append(named, p)
		}
	}
	if len(named) == 0 {
		return "none besides maintainers and admins"
	}
	return strings.Join(named, ", ") + ", plus maintainers and admins"
}

func pluralNoun(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
