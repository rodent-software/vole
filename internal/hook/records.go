package hook

// Who may report a run result.
//
// A finished attempt's record is written by the runner that ran it: the party that
// did the work states what came of it, signs the commit and pushes it with the
// artifacts the build published. The gate's question is not "is this record well
// formed" but "was this account allowed to be the one that reported this attempt",
// and the answer is the same allowlist that decides who may lease a job —
// `vole acl runners`. Admins are implicit there for the same reason as everywhere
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
	"os"
	"strings"

	"github.com/rodent-software/vole/internal/acl"
	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/identity"
	"github.com/rodent-software/vole/internal/runs"
)

func recordFindings(g *gitx.Repo, c change, a *acl.ACL, actor, actorID, repoName, usersDB, runsDB string, who func(string) string) []string {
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
				"An admin can allow that account with `vole acl runners %s --add %s`",
			c.ref, actor, repoName, people, repoName, actor))
	}
	keys, err := rosterKeys(usersDB, actorID)
	if err != nil {
		return append(problems, fmt.Sprintf("%s: cannot check who %s is, refusing the record: %v", c.ref, actor, err))
	}
	signers, err := allowedSigners(keys, actorID)
	if err != nil {
		return append(problems, fmt.Sprintf("%s: %v", c.ref, err))
	}
	defer os.Remove(signers)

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
		problems = append(problems, recordProblems(g, store, signers, rec, actor, actorID, repoName)...)
	}
	return problems
}

// recordProblems checks one added record against the account that pushed it, the
// signature on the commit that carries it, and the job the queue handed out.
func recordProblems(g *gitx.Repo, store *runs.Store, signers string, rec runs.Record, actor, actorID, repoName string) []string {
	where := runs.RecordPath(rec.RunID, rec.Attempt)
	var out []string

	// The signer is not the pusher's to choose: the file names an account, and the
	// commit has to be signed by that account, or the name is decoration.
	if rec.Signer != actorID {
		out = append(out, fmt.Sprintf(
			"%s: the record names %s as the account that reported it, but %s pushed it; "+
				"a runner reports its own results", where, rec.Signer, actor))
	}

	// The signature is the attestation, so this is the check the record exists for.
	// The allowed-signers file holds only this account's keys, so a good signature is
	// one this account could have made.
	if rec.Commit == "" {
		out = append(out, fmt.Sprintf("%s: the commit that adds the record could not be found", where))
	} else if principal, fp, err := g.VerifyCommitSignature(rec.Commit, signers); err != nil {
		out = append(out, fmt.Sprintf(
			"%s: the commit %s that carries this record is not signed by a key of %s (%s)",
			where, short(rec.Commit), actor, err))
	} else {
		if principal != actorID {
			out = append(out, fmt.Sprintf(
				"%s: the signature names %s, not %s", where, principal, actor))
		}
		if rec.Key != fp {
			out = append(out, fmt.Sprintf(
				"%s: the record names key %s but the commit was signed with %s", where, rec.Key, fp))
		}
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
		rec.WorkflowSHA != run.WorkflowSHA || rec.Job != run.Job || rec.StepsSHA != run.StepsSHA:
		out = append(out, fmt.Sprintf(
			"%s: the record describes a different job than the one this instance queued for %s "+
				"(it must name the commit, workflow and job it was handed)", where, rec.RunID))
	}
	return out
}

// allowedSigners writes an OpenSSH allowed-signers file holding one account's keys,
// with the account id as the principal. It is the whole identity rule for a signed
// commit: a signature verifies only if one of these keys made it, and the principal
// git reports is the account, not whatever name the commit claims.
//
// The file is temporary because it is per-push state, not configuration: the roster is
// the configuration.
func allowedSigners(keys []identity.Key, principal string) (string, error) {
	var b strings.Builder
	for _, k := range keys {
		f := strings.Fields(k.Line)
		if len(f) < 2 {
			continue
		}
		fmt.Fprintf(&b, "%s %s %s\n", principal, f[0], f[1])
	}
	if b.Len() == 0 {
		return "", fmt.Errorf("%s has no keys a commit could be signed with", principal)
	}
	f, err := os.CreateTemp("", "vole-allowed-signers-*")
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// rosterKeys loads the keys the account holds now. A retired key cannot report, which
// is the point of retiring it.
func rosterKeys(usersDB, accountID string) ([]identity.Key, error) {
	if usersDB == "" {
		return nil, fmt.Errorf("this instance has no roster, so a record cannot be attributed to anybody")
	}
	store, err := identity.Open(usersDB)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	acct, err := store.Find(accountID)
	if err != nil {
		return nil, err
	}
	if acct == nil {
		return nil, fmt.Errorf("no account %s", accountID)
	}
	return acct.Keys, nil
}

// describe renders a run's queue state for a refusal.
func describe(run *runs.Run) string {
	if run.LeaseOwner == "" {
		return run.Status
	}
	return run.Status + " on " + run.LeaseOwner
}
