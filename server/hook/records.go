package hook

// Who may report a run result.
//
// A finished attempt's record is written by the runner that ran it: the party that
// did the work states what came of it, signs the commit and pushes it with the
// artifacts the build published. The gate's question is not "is this record well
// formed" but "was this account allowed to be the one that reported this attempt",
// and the answer is the same allowlist that decides who may lease a job —
// `vole admin acl runners`. Admins are implicit there for the same reason as everywhere
// else: they can rewrite the list.
//
// Two further rules make the record describe something that actually happened. The
// commit that adds it must be signed by a key the pushing account holds — that
// signature is the whole attestation, so an unsigned record is a claim nobody can
// check — and the record must describe the job the queue handed to that account: the
// same run, the same attempt, the same commit, workflow and job. Without the second
// rule an allowed runner could report a green result for a commit nobody asked it to
// build, or invent attempt 99 for a finished run and have the next rebuild believe it.

import (
	"fmt"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/access"
)

func recordFindings(g *git.Repo, c change, a *access.ACL, actor, actorID, repoName, usersDB, runsDB string, who func(string) string) []string {
	added, problems, err := runs.CheckPush(g, c.old, c.new)
	if err != nil {
		return []string{fmt.Sprintf("%s: cannot read the run records in this push: %v", c.ref, err)}
	}
	if len(added) == 0 {
		return problems
	}
	if a == nil || !a.CanReport(actorID) {
		people := "none named, so only admins"
		if a != nil {
			people = runnerSummary(a, who)
		}
		return append(problems, fmt.Sprintf(
			"%s: %s reported a run result but is not a runner for %s (runners: %s). "+
				"An admin can allow that account with `vole admin acl runners %s --add %s`",
			c.ref, actor, repoName, people, repoName, actor))
	}
	if runsDB == "" {
		return append(problems, fmt.Sprintf(
			"%s: this instance has no run queue, so a run result has nothing to be a result of", c.ref))
	}
	store, err := runs.Open(runsDB)
	if err != nil {
		return append(problems, fmt.Sprintf("%s: cannot open the run queue: %v", c.ref, err))
	}
	defer store.Close()

	for _, rec := range added {
		problems = append(problems, recordProblems(g, store, rec, actor, actorID, repoName)...)
	}
	return problems
}

// recordProblems checks one added record against the account that pushed it and the job
// the queue handed out. Attribution is the boundary's: the record has to name the
// account that pushed it, and that is the same rule an issue's author and an approval's
// owner follow. There is no signature to check, because there is no signature anywhere
// else either.
func recordProblems(g *git.Repo, store *runs.Store, rec runs.Record, actor, actorID, repoName string) []string {
	where := runs.RecordPath(rec.RunID, rec.Attempt)
	var out []string

	// The signer is not the pusher's to choose: the file names an account, and the
	// commit has to be signed by that account, or the name is decoration.
	if rec.Signer != actorID {
		out = append(out, fmt.Sprintf(
			"%s: the record names %s as the account that reported it, but %s pushed it; "+
				"a runner reports its own results", where, rec.Signer, actor))
	}

	// The record has to be in a commit, because the commit is what the branch carries and
	// what a reader follows back to the bytes.
	if rec.Commit == "" {
		out = append(out, fmt.Sprintf("%s: the commit that adds the record could not be found", where))
	}

	if rec.Repo != repoName {
		out = append(out, fmt.Sprintf("%s: the record says it ran in %q, not %s", where, rec.Repo, repoName))
	}
	run, err := store.Get(rec.RunID)
	if err != nil {
		return append(out, fmt.Sprintf("%s: cannot read the run: %v", where, err))
	}
	if run == nil {
		return append(out, fmt.Sprintf("%s: %s is not a run this instance queued", where, rec.RunID))
	}
	switch {
	case run.Repo != repoName:
		out = append(out, fmt.Sprintf("%s: run %s belongs to %s", where, rec.RunID, run.Repo))
	case run.Status != runs.StatusRunning || run.LeaseOwner != actorID:
		out = append(out, fmt.Sprintf(
			"%s: %s is not running under %s's lease right now (%s), so only the runner holding it can report it",
			where, rec.RunID, actor, describe(run)))
	case run.Attempts != rec.Attempt:
		out = append(out, fmt.Sprintf("%s: the queue is on attempt %d for %s, not %d",
			where, run.Attempts, rec.RunID, rec.Attempt))
	case rec.SHA != run.SHA || rec.Ref != run.Ref || rec.Workflow != run.Workflow ||
		rec.WorkflowSHA != run.WorkflowSHA || rec.Job != run.Job || rec.StepsSHA != run.StepsSHA ||
		(run.Image != "" && (rec.Image != run.Image || rec.ImageFile != run.ImageFile || rec.ImageSHA != run.ImageSHA)):
		out = append(out, fmt.Sprintf(
			"%s: the record describes a different job than the one this instance queued for %s "+
				"(it must name the commit, workflow and job it was handed)", where, rec.RunID))
	}
	return out
}

// describe renders a run's queue state for a refusal.
func describe(run *runs.Run) string {
	if run.LeaseOwner == "" {
		return run.Status
	}
	return run.Status + " on " + run.LeaseOwner
}
