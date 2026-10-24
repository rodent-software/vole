package hook

import (
	"fmt"
	"strings"

	"github.com/rodent-software/vole/ci"
	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/internal/format"
)

// checkGaps reports which required CI jobs have not passed for a commit.
//
// The question is asked of the commit being landed — the approved head — not of
// the merge commit a person may be pushing, because CI runs on what was reviewed;
// a merge commit is a new object nobody built.
// checkGaps reports what a protected branch is still waiting for. A green run only
// counts when the host has allowed the account that reported it: a required check is
// a claim about a commit, and without that rule any writer could satisfy it by
// running CI on their own machine and saying it passed.
func checkGaps(g *git.Repo, runsDB, repo, sha, branch string, a *access.ACL, names func(string) string) ([]string, error) {
	wfs, problems := ci.At(g, sha)
	if len(problems) > 0 {
		return nil, fmt.Errorf("cannot read the workflows at %s: %s", format.SHA(sha), strings.Join(problems, "; "))
	}
	var required []*ci.Workflow
	for _, wf := range wfs {
		if wf.Applies(branch) {
			required = append(required, wf)
		}
	}
	if len(required) == 0 {
		return nil, nil // nothing to run, so nothing to wait for
	}
	if runsDB == "" {
		return nil, fmt.Errorf("this repository has workflows but no queue is configured, so required checks can never pass")
	}
	store, err := runs.Open(runsDB)
	if err != nil {
		return nil, fmt.Errorf("cannot open the run queue: %w", err)
	}
	defer store.Close()

	results, err := store.ForSHA(repo, sha)
	if err != nil {
		return nil, fmt.Errorf("cannot read run results: %w", err)
	}

	var gaps []string
	for _, wf := range required {
		for _, job := range wf.Jobs {
			run := results[runs.Key(wf.Path, job.ID)]
			switch {
			case run == nil:
				gaps = append(gaps, fmt.Sprintf(
					"%s: job %q has no run for %s — push the branch and let CI run on it "+
						"(this job filters on [%s]; a commit tested only on other branches has no result here)",
					wf.Path, job.ID, format.SHA(sha), strings.Join(wf.Branches, " ")))
			case run.Status == runs.StatusFailed:
				gaps = append(gaps, fmt.Sprintf(
					"%s: job %q failed for %s (exit %d)", wf.Path, job.ID, format.SHA(sha), run.ExitCode))
			case run.Status == runs.StatusCanceled:
				gaps = append(gaps, fmt.Sprintf(
					"%s: job %q was canceled for %s", wf.Path, job.ID, format.SHA(sha)))
			case run.Status != runs.StatusSuccess:
				gaps = append(gaps, fmt.Sprintf(
					"%s: job %q is %s for %s; wait for it to finish", wf.Path, job.ID, run.Status, format.SHA(sha)))
			}
			if run == nil || run.Status != runs.StatusSuccess {
				continue
			}
			// The result has to be attributable to somebody the host allowed, or it
			// is a green light from a party with nothing at stake in this branch.
			att, err := store.Attestation(run.ID)
			if err != nil {
				return nil, fmt.Errorf("cannot read who reported the run for %s: %w", format.SHA(sha), err)
			}
			switch {
			case att == nil:
				gaps = append(gaps, fmt.Sprintf(
					"%s: job %q passed for %s but the result is unsigned, so it cannot count as a check; "+
						"re-run it with a current `vole runner`", wf.Path, job.ID, format.SHA(sha)))
			case a != nil && !a.CanReport(att.Signer):
				gaps = append(gaps, fmt.Sprintf(
					"%s: job %q passed for %s, but %s reported it and is not a runner for this "+
						"repository (runners: %s) — so the result is recorded and does not count. "+
						"An admin can allow that account with `vole admin acl runners %s --add %s`, "+
						"or a permitted runner can run the job",
					wf.Path, job.ID, format.SHA(sha), names(att.Signer),
					runnerSummary(a, names), repo, att.Signer))
			}
		}
	}
	return gaps, nil
}

// runnerSummary renders the allowlist for a message. Admins are named as implicit
// because an operator reading the refusal needs to know who already counts.
func runnerSummary(a *access.ACL, names func(string) string) string {
	if len(a.Runners) == 0 {
		return "none named, so only admins"
	}
	out := make([]string, 0, len(a.Runners))
	for _, r := range a.Runners {
		out = append(out, names(r))
	}
	return strings.Join(out, ", ") + " and admins"
}
