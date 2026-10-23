package hook

import (
	"fmt"
	"strings"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/runs"
	"github.com/rodent-software/vole/internal/workflow"
)

// checkGaps reports which required CI jobs have not passed for a commit.
//
// The question is asked of the commit being landed — the approved head — not of
// the merge commit a person may be pushing, because CI runs on what was reviewed;
// a merge commit is a new object nobody built.
func checkGaps(g *gitx.Repo, runsDB, repo, sha, branch string) ([]string, error) {
	wfs, problems := workflow.At(g, sha)
	if len(problems) > 0 {
		return nil, fmt.Errorf("cannot read the workflows at %s: %s", short(sha), strings.Join(problems, "; "))
	}
	var required []*workflow.Workflow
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
					wf.Path, job.ID, short(sha), strings.Join(wf.Branches, " ")))
			case run.Status == runs.StatusFailed:
				gaps = append(gaps, fmt.Sprintf(
					"%s: job %q failed for %s (exit %d)", wf.Path, job.ID, short(sha), run.ExitCode))
			case run.Status == runs.StatusCanceled:
				gaps = append(gaps, fmt.Sprintf(
					"%s: job %q was canceled for %s", wf.Path, job.ID, short(sha)))
			case run.Status != runs.StatusSuccess:
				gaps = append(gaps, fmt.Sprintf(
					"%s: job %q is %s for %s; wait for it to finish", wf.Path, job.ID, run.Status, short(sha)))
			}
		}
	}
	return gaps, nil
}
