package ssh

// Reading and managing a run over the SSH channel.
//
//	vole-run-list   <repository> <status|-> <branch|-> <sha|-> <limit>
//	vole-run-show   <repository> <run-id>
//	vole-run-log    <repository> <run-id> <attempt|0> <step|0>
//	vole-run-cancel <repository> <run-id>
//	vole-run-rerun  <repository> <run-id>
//
// The queue and its logs are instance-side, so the CLI asks the server the same way
// `vole change merge` does. The read verbs are the CLI half of the runs page and a
// run page's log; the write verbs are the counterparts of its buttons. The same
// account that may look at a page may look here, the same status decides what a
// command means, and the audit record names the account, the repository, and the run.
//
// The verbs are not a shell. Each takes one repository and, except for list, one run
// id, and answers one line or one log. A reader sees the same rows the browser shows
// for that repository; a run from another repository is not found, even when the id
// is known.

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/id"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/internal/audit"
	"rodent.software/vole/internal/format"
)

// maxRunListLimit bounds one listing. A diagnosis reads the newest few runs; a
// larger answer is a page, and the runs page already has one.
const maxRunListLimit = 200

// openRunScope resolves the repository and capability shared by every run verb. It
// writes the refusal to out and reports false when the caller should stop. Reading a
// run is the repository's read capability, the same rule the runs page uses; managing
// one is checked separately by openRunFor, because a reader may look and may not act.
func (s *Server) openRunScope(out io.Writer, argv []string, user, usage string) (string, *access.ACL, bool) {
	if len(argv) != 3 {
		fmt.Fprintf(out, "vole: usage: %s\n", usage)
		return "", nil, false
	}
	name, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(out, "vole: invalid repository name\n")
		return "", nil, false
	}
	runID := strings.TrimSpace(argv[2])
	if !id.Valid(runID) {
		fmt.Fprintf(out, "vole: %q is not a run id; use the 26-character id from the run page\n", runID)
		return "", nil, false
	}
	if s.cfg.Runs == nil {
		fmt.Fprint(out, "vole: this instance has no CI queue\n")
		return "", nil, false
	}
	m, err := s.cfg.Repos.Open(name)
	if err != nil {
		fmt.Fprintf(out, "vole: repository %q not found\n", name)
		return "", nil, false
	}
	a, err := m.ACL()
	if err != nil {
		fmt.Fprintf(out, "vole: cannot read access rules for %s\n", name)
		return "", nil, false
	}
	role := a.EffectiveRole(user, s.cfg.Identity != nil && s.cfg.Identity.IsAdmin(user))
	if !role.AtLeast(access.Read) {
		fmt.Fprintf(out, "vole: %s may not read runs in %s\n", user, name)
		return "", nil, false
	}
	return name, a, true
}

// runIn fetches the run named by argv, scoped to name. An id from another repository
// is a miss, not a cross-repository read.
func (s *Server) runIn(out io.Writer, name, runID string) (*runs.Run, bool) {
	run, err := s.cfg.Runs.Get(runID)
	if err != nil {
		fmt.Fprintf(out, "vole: cannot read run %s: %v\n", runID, err)
		return nil, false
	}
	if run == nil || run.Repo != name {
		fmt.Fprintf(out, "vole: no run %s in %s\n", runID, name)
		return nil, false
	}
	return run, true
}

// openRunFor resolves the target of a run-management verb. Both verbs ask the same
// questions in the same order, so a name that is refused for one is refused for the
// other with the same words: the account, the repository, the maintainer capability,
// and then the run.
func (s *Server) openRunFor(ch Session, argv []string, user, usage string) (*runs.Run, string, bool) {
	name, a, ok := s.openRunScope(ch, argv, user, usage)
	if !ok {
		return nil, "", false
	}
	// Managing a run is the maintainer capability, not triage of one item. This is
	// the same check the browser's actions make, on the account this key resolved to.
	if !a.CanTriage(user) {
		fmt.Fprintf(ch, "vole: %s may not manage runs in %s; only a maintainer or admin may manage CI\n", user, name)
		return nil, "", false
	}
	run, ok := s.runIn(ch, name, strings.TrimSpace(argv[2]))
	if !ok {
		return nil, "", false
	}
	return run, name, true
}

// openRunForRead resolves one run for a verb that only looks. It is openRunScope plus
// the run itself; the read capability was already checked.
func (s *Server) openRunForRead(out io.Writer, argv []string, user, usage string) (*runs.Run, string, *access.ACL, bool) {
	name, a, ok := s.openRunScope(out, argv, user, usage)
	if !ok {
		return nil, "", nil, false
	}
	run, ok := s.runIn(out, name, strings.TrimSpace(argv[2]))
	if !ok {
		return nil, "", nil, false
	}
	return run, name, a, true
}

// serveRunList answers the runs page as lines. The fields are tab-separated and fixed
// in order because the client formats them; they are the run page's own columns.
func (s *Server) serveRunList(ch Session, argv []string, user string) int {
	if len(argv) != 6 {
		fmt.Fprint(ch, "vole: usage: vole-run-list <repository> <status|-> <branch|-> <sha|-> <limit>\n")
		return 129
	}
	name, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(ch, "vole: invalid repository name\n")
		return 129
	}
	if s.cfg.Runs == nil {
		fmt.Fprint(ch, "vole: this instance has no CI queue\n")
		return 1
	}
	m, err := s.cfg.Repos.Open(name)
	if err != nil {
		fmt.Fprintf(ch, "vole: repository %q not found\n", name)
		return 1
	}
	a, err := m.ACL()
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read access rules for %s\n", name)
		return 1
	}
	role := a.EffectiveRole(user, s.cfg.Identity != nil && s.cfg.Identity.IsAdmin(user))
	if !role.AtLeast(access.Read) {
		fmt.Fprintf(ch, "vole: %s may not read runs in %s\n", user, name)
		return 1
	}

	status := dash(argv[2])
	if status != "" && !runs.ValidStatus(status) {
		fmt.Fprintf(ch, "vole: %q is not a run status; use queued, running, success, failed, canceled or error\n", status)
		return 129
	}
	branch := dash(argv[3])
	sha := strings.ToLower(dash(argv[4]))
	if sha != "" {
		if len(sha) < 4 || len(sha) > 40 || !isHex(sha) {
			fmt.Fprintf(ch, "vole: %q is not a commit id or prefix\n", argv[4])
			return 129
		}
	}
	limit, err := strconv.Atoi(dash(argv[5]))
	if err != nil || limit < 1 || limit > maxRunListLimit {
		fmt.Fprintf(ch, "vole: limit must be between 1 and %d\n", maxRunListLimit)
		return 129
	}

	list, err := s.cfg.Runs.Search(name, runs.SearchFilter{
		Status: status, Branch: branch, SHA: sha, Limit: limit,
	})
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read the queue: %v\n", err)
		return 1
	}
	for _, r := range list {
		hasLog := "no"
		if r.HasLog {
			hasLog = "yes"
		}
		fmt.Fprintf(ch, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%d\t%s\t%s\n",
			r.ID, r.Status, r.Workflow, r.Job, r.Branch, r.SHA, r.Trigger,
			r.TriggerTitle(), r.ExitCode, r.Attempts, hasLog, r.Created.Format(time.RFC3339))
	}
	return 0
}

// serveRunShow answers one run the way the run page does: what it ran, how it ended,
// the steps that ran, the attempts that have a log, and whether the result counts as
// a check. It is the page a failure is diagnosed on, in text.
func (s *Server) serveRunShow(ch Session, argv []string, user string) int {
	run, name, acl, ok := s.openRunForRead(ch, argv, user, "vole-run-show <repository> <run-id>")
	if !ok {
		return 129
	}

	rec, recErr := s.cfg.Runs.NewestAttempt(run.ID)
	if recErr != nil {
		fmt.Fprintf(ch, "vole: cannot read the attempt record: %v\n", recErr)
	}
	// A requeued run is on a newer attempt. The previous attempt's steps are history,
	// reachable through its log; showing them as this attempt's would be a lie.
	if rec != nil && rec.Attempt != run.Attempts {
		rec = nil
	}
	logs, err := s.cfg.Runs.AttemptLogs(run.ID)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read the logs: %v\n", err)
	}
	arts, err := s.cfg.Runs.Artifacts(run.ID)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read the artifacts: %v\n", err)
	}
	pins, err := s.cfg.Runs.PinnedInputs(run.ID)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read the inputs: %v\n", err)
	}
	cov, err := s.cfg.Runs.Coverage(run.ID)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read the coverage: %v\n", err)
	}
	att, err := s.cfg.Runs.Attestation(run.ID)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read who reported the run: %v\n", err)
	}

	fmt.Fprintf(ch, "id:         %s\n", run.ID)
	fmt.Fprintf(ch, "repository: %s\n", name)
	fmt.Fprintf(ch, "status:     %s\n", runStatusLine(run))
	if run.FailureMessage != "" {
		fmt.Fprintf(ch, "failure:    %s\n", run.FailureMessage)
	}
	fmt.Fprintf(ch, "workflow:   %s\n", nameAndPath(run.WorkflowTitle(), run.Workflow))
	fmt.Fprintf(ch, "job:        %s\n", nameAndPath(run.JobTitle(), run.Job))
	fmt.Fprintf(ch, "commit:     %s\n", commitLine(run))
	if run.ImageRepo != "" {
		fmt.Fprintf(ch, "image:      %s (sha256 %s)\n",
			ci.PinProvenance(run.ImageRepo+":"+run.ImagePath, run.ImageRequestedRef, run.ImageRef), run.ImageSHA)
	}
	if run.LibraryRepo != "" {
		fmt.Fprintf(ch, "job definition: %s (blob %s sha256 %s; files sha256 %s)\n",
			ci.PinProvenance(run.LibraryRepo+"/"+run.LibraryPath, run.LibraryRequestedRef, run.LibraryRef),
			run.LibraryWorkflowSHA, run.LibraryWorkflowDigest, run.LibraryDigest)
	}
	if bindings := run.SecretBindings(); len(bindings) > 0 {
		parts := make([]string, 0, len(bindings))
		for _, b := range bindings {
			parts = append(parts, b.Name+" <- "+b.Source)
		}
		fmt.Fprintf(ch, "secrets:    %s\n", strings.Join(parts, ", "))
	}
	if t := run.TriggerTitle(); t != "" {
		fmt.Fprintf(ch, "trigger:    %s\n", t)
	}
	if run.ConcurrencyGroup != "" {
		mode := run.ConcurrencyPolicy
		if run.ConcurrencyScope != "" {
			mode = run.ConcurrencyScope + " " + mode
		}
		if run.ConcurrencyCancelInProgress {
			mode += ", cancel-in-progress"
		}
		if run.NonInterruptible {
			mode += ", non-interruptible"
		}
		fmt.Fprintf(ch, "concurrency: %s (%s)\n", run.ConcurrencyGroup, mode)
	}
	if run.SupersededBy != "" {
		fmt.Fprintf(ch, "superseded: %s\n", run.SupersededBy)
	}
	fmt.Fprintf(ch, "attempt:    %d\n", run.Attempts)
	if run.RetryMaxAttempts > 0 {
		fmt.Fprintf(ch, "retry:      up to %d attempts, %s backoff\n", run.RetryMaxAttempts, run.RetryBackoff)
	}
	if run.WaitingForRetry() {
		fmt.Fprintf(ch, "retrying:   attempt %d failed; next attempt at %s\n",
			run.Attempts, run.NextAttemptAt.Format(time.RFC3339))
	}
	fmt.Fprintf(ch, "created:    %s\n", run.Created.Format(time.RFC3339))
	if !run.Started.IsZero() {
		fmt.Fprintf(ch, "started:    %s\n", run.Started.Format(time.RFC3339))
	}
	if !run.Finished.IsZero() {
		fmt.Fprintf(ch, "finished:   %s\n", run.Finished.Format(time.RFC3339))
	}
	fmt.Fprintf(ch, "duration:   %s\n", format.Duration(run.Duration()))
	if run.LeaseOwner != "" {
		fmt.Fprintf(ch, "runner:     %s\n", run.LeaseOwner)
	}
	counts, why := runCounts(run, acl, att)
	if counts {
		fmt.Fprint(ch, "counts:     yes\n")
	} else {
		fmt.Fprintf(ch, "counts:     no (%s)\n", why)
	}

	fmt.Fprint(ch, "steps:\n")
	if rec == nil {
		label := "not reported"
		switch run.Status {
		case runs.StatusQueued:
			label = "queued"
		case runs.StatusRunning:
			label = "waiting"
		case runs.StatusCanceled:
			label = "not run"
		}
		for i, step := range run.Steps {
			fmt.Fprintf(ch, "  %d. %-24s %s\n", i+1, step.Name, label)
		}
	} else {
		if rec.Setup != nil {
			status, label := "ok", ""
			if rec.Setup.Exit != 0 {
				status, label = "failed", fmt.Sprintf(" (exit %d)", rec.Setup.Exit)
				if run.Status == runs.StatusCanceled {
					status, label = "stopped", ""
				}
			}
			log := ""
			if rec.Setup.LogSize > 0 {
				log = ", log " + format.Bytes(rec.Setup.LogSize)
			}
			fmt.Fprintf(ch, "  -  %-24s %-8s %s%s%s\n", rec.Setup.Name, status,
				format.Duration(rec.Setup.Duration()), log, label)
		}
		for i, step := range rec.Steps {
			status, label := "ok", ""
			if step.Exit != 0 {
				status, label = "failed", fmt.Sprintf(" (exit %d)", step.Exit)
				if run.Status == runs.StatusCanceled {
					status, label = "stopped", ""
				}
			}
			log := ""
			if step.LogSize > 0 {
				log = ", log " + format.Bytes(step.LogSize)
			}
			fmt.Fprintf(ch, "  %d. %-24s %-8s %s%s%s\n", i+1, step.Name, status,
				format.Duration(step.Duration()), log, label)
		}
		for i := len(rec.Steps); i < len(run.Steps); i++ {
			fmt.Fprintf(ch, "  %d. %-24s not run\n", i+1, run.Steps[i].Name)
		}
	}

	if len(logs) == 0 {
		fmt.Fprint(ch, "logs:       (none)\n")
	} else {
		fmt.Fprint(ch, "logs:\n")
		for _, l := range logs {
			fmt.Fprintf(ch, "  attempt %d  %s  %s\n", l.Attempt, format.Bytes(l.Size), l.Created.Format(time.RFC3339))
		}
	}
	if len(pins) == 0 {
		fmt.Fprint(ch, "inputs:     (none)\n")
	} else {
		fmt.Fprint(ch, "inputs:\n")
		for _, pin := range pins {
			fmt.Fprintf(ch, "  %s <- %s at %s (run %s %s attempt %d)\n",
				pin.Artifact, pin.ProducerJob, pin.Path, pin.ProducerRun, format.OID(pin.Digest), pin.ProducerAttempt)
		}
	}
	if len(arts) == 0 {
		fmt.Fprint(ch, "artifacts:  (none)\n")
	} else {
		fmt.Fprint(ch, "artifacts:\n")
		for _, art := range arts {
			fmt.Fprintf(ch, "  %s  %s\n", art.Name, format.Bytes(art.Size))
		}
	}
	if cov == nil {
		fmt.Fprint(ch, "coverage:   (none)\n")
	} else if cov.ParseError != "" {
		fmt.Fprintf(ch, "coverage:   %s (%s), could not parse: %s\n", cov.Path, cov.Format, cov.ParseError)
	} else {
		fmt.Fprintf(ch, "coverage:   %s (%d/%d lines, %s)\n",
			cov.PercentText(), cov.LinesCovered, cov.LinesTotal, cov.Format)
	}
	return 0
}

// serveRunLog streams one attempt's log, or one step's byte range inside it, as the
// bytes the runner wrote. The output is the data, so every refusal goes to the
// session's stderr; a caller that redirects stdout gets a log or an empty file, never
// an error message at the top of it.
func (s *Server) serveRunLog(ch Session, argv []string, user string, cred *runs.RunCredential) int {
	out := ch.Stderr()
	if len(argv) != 5 {
		fmt.Fprint(out, "vole: usage: vole-run-log <repository> <run-id> <attempt|0> <step|0>\n")
		return 129
	}
	name, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(out, "vole: invalid repository name\n")
		return 129
	}
	runID := strings.TrimSpace(argv[2])
	if !id.Valid(runID) {
		fmt.Fprintf(out, "vole: %q is not a run id; use the 26-character id from the run page\n", runID)
		return 129
	}
	attempt, attemptErr := strconv.Atoi(strings.TrimSpace(argv[3]))
	step, stepErr := strconv.Atoi(strings.TrimSpace(argv[4]))
	if attemptErr != nil || attempt < 0 || stepErr != nil || step < 0 {
		fmt.Fprint(out, "vole: attempt and step are numbers; 0 means the default\n")
		return 129
	}
	if s.cfg.Runs == nil {
		fmt.Fprint(out, "vole: this instance has no CI queue\n")
		return 1
	}
	if s.cfg.Logs == nil {
		fmt.Fprint(out, "vole: this instance has no log directory\n")
		return 1
	}
	if cred != nil {
		if cred.Repo != name {
			fmt.Fprintf(out, "vole: this job's credential is for %q, not %q\n", cred.Repo, name)
			return 1
		}
		// A job credential may read one log: the run that triggered its job. The
		// producer is pinned on the job when it is queued, so this is a single
		// scoped read rather than access to the repository's run history.
		consumer, err := s.cfg.Runs.Get(cred.RunID)
		if err != nil {
			fmt.Fprintf(out, "vole: cannot read this job's run: %v\n", err)
			return 1
		}
		if consumer == nil || consumer.TriggerRunID == "" || consumer.TriggerRunID != runID {
			fmt.Fprint(out, "vole: a job credential may only read the log of its triggering run\n")
			return 1
		}
	}
	m, err := s.cfg.Repos.Open(name)
	if err != nil {
		fmt.Fprintf(out, "vole: repository %q not found\n", name)
		return 1
	}
	acl, err := m.ACL()
	if err != nil {
		fmt.Fprintf(out, "vole: cannot read access rules for %s\n", name)
		return 1
	}
	role := acl.EffectiveRole(user, s.cfg.Identity != nil && s.cfg.Identity.IsAdmin(user))
	if !role.AtLeast(access.Read) {
		fmt.Fprintf(out, "vole: %s may not read runs in %s\n", user, name)
		return 1
	}
	run, ok := s.runIn(out, name, runID)
	if !ok {
		return 1
	}

	// The default is the attempt the run is on while it runs, and the newest logged
	// attempt after it has finished. That is the attempt a reader means by "the log".
	logs, err := s.cfg.Runs.AttemptLogs(run.ID)
	if err != nil {
		fmt.Fprintf(out, "vole: cannot read the log index: %v\n", err)
		return 1
	}
	if attempt == 0 {
		attempt = run.Attempts
		if run.Status != runs.StatusRunning && run.Status != runs.StatusQueued && len(logs) > 0 {
			attempt = logs[len(logs)-1].Attempt
		}
	}
	if attempt < 1 {
		fmt.Fprint(out, "vole: this run has not started, so it has no log yet\n")
		return 1
	}

	var offset, length int64 = 0, -1
	if step > 0 {
		rec, err := s.cfg.Runs.Attempt(run.ID, attempt)
		if err != nil {
			fmt.Fprintf(out, "vole: cannot read attempt %d: %v\n", attempt, err)
			return 1
		}
		if rec == nil || step > len(rec.Steps) {
			fmt.Fprintf(out, "vole: attempt %d has no step %d\n", attempt, step)
			return 1
		}
		sr := rec.Steps[step-1]
		if sr.LogSize <= 0 || sr.LogOffset < 0 {
			fmt.Fprintf(out, "vole: step %d of attempt %d has no log\n", step, attempt)
			return 1
		}
		offset, length = sr.LogOffset, sr.LogSize
	}

	f, info, err := s.cfg.Logs.Open(run.Repo, run.ID, attempt)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(out, "vole: attempt %d has no log (it may not have produced output, or its runner was killed)\n", attempt)
			return 1
		}
		fmt.Fprintf(out, "vole: cannot open the log: %v\n", err)
		return 1
	}
	defer f.Close()
	if length < 0 {
		length = info.Size() - offset
	}
	if offset > info.Size() || offset+length > info.Size() {
		fmt.Fprintf(out, "vole: step %d of attempt %d points outside its log\n", step, attempt)
		return 1
	}
	if _, err := io.CopyN(ch, f, length); err != nil {
		s.cfg.Log.Warn("ssh: run log copy failed", "run", run.ID, "attempt", attempt, "err", err)
		return 1
	}
	return 0
}

func (s *Server) serveRunCancel(ch Session, argv []string, user string) int {
	run, name, ok := s.openRunFor(ch, argv, user, "vole-run-cancel <repository> <run-id>")
	if !ok {
		return 129
	}
	now := time.Now().UTC()
	switch run.Status {
	case runs.StatusQueued:
		canceled, err := s.cfg.Runs.CancelQueued(run.ID, name, user, now)
		if err != nil {
			fmt.Fprintf(ch, "vole: cannot cancel %s: %v\n", run.ID, err)
			return 1
		}
		if !canceled {
			fmt.Fprintf(ch, "vole: %s started before it could be canceled; try again\n", run.ID)
			return 1
		}
		s.auditRun("run.cancel", user, name, run.ID)
		fmt.Fprintf(ch, "canceled %s while it was waiting for a runner\n", run.ID)
		return 0
	case runs.StatusRunning:
		canceled, err := s.cfg.Runs.CancelRunning(run.ID, name, user, now)
		if err != nil {
			fmt.Fprintf(ch, "vole: cannot stop %s: %v\n", run.ID, err)
			return 1
		}
		if !canceled {
			fmt.Fprintf(ch, "vole: %s finished before it could be stopped\n", run.ID)
			return 1
		}
		s.auditRun("run.cancel", user, name, run.ID)
		fmt.Fprintf(ch, "asked %s to stop; its runner stops at the next heartbeat\n", run.ID)
		return 0
	default:
		fmt.Fprintf(ch, "vole: %s is %s and cannot be canceled; only a queued or running run can be canceled\n",
			run.ID, run.Status)
		return 1
	}
}

func (s *Server) serveRunRerun(ch Session, argv []string, user string) int {
	run, name, ok := s.openRunFor(ch, argv, user, "vole-run-rerun <repository> <run-id>")
	if !ok {
		return 129
	}
	if run.Status == runs.StatusQueued || run.Status == runs.StatusRunning {
		fmt.Fprintf(ch, "vole: %s is %s and has not finished yet; only a finished run can be rerun\n",
			run.ID, run.Status)
		return 1
	}
	queued, err := s.cfg.Runs.Requeue(run.ID, name, time.Now().UTC())
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot queue %s again: %v\n", run.ID, err)
		return 1
	}
	if !queued {
		fmt.Fprintf(ch, "vole: %s changed before it could be rerun; try again\n", run.ID)
		return 1
	}
	s.auditRun("run.rerun", user, name, run.ID)
	fmt.Fprintf(ch, "queued %s again with the same pinned job\n", run.ID)
	return 0
}

// auditRun records the decision. It is the same action name the browser writes,
// because it is the same action: the transport is not what an operator looking for
// canceled or rerun work wants to filter on. A failure is reported in the server log
// rather than refusing the action, which has already happened in the queue — the
// rule the browser's audit follows for the same reason.
func (s *Server) auditRun(action, user, repo, runID string) {
	if err := audit.Append(s.cfg.AuditPath, audit.Record{
		Action:  action,
		Actor:   user,
		Subject: repo,
		Detail:  runID,
	}); err != nil {
		s.cfg.Log.Error("audit log write failed", "account", user, "repo", repo, "run", runID, "error", err)
	}
}

// runStatusLine is the stored status with the one fact the status alone does not
// carry. "error" is a run that never started, so it says that rather than sounding
// like a verdict about the commit.
func runStatusLine(r *runs.Run) string {
	switch r.Status {
	case runs.StatusError:
		return "error (could not run; nothing was tested)"
	case runs.StatusFailed:
		return fmt.Sprintf("failed (exit %d)", r.ExitCode)
	default:
		return r.Status
	}
}

// nameAndPath avoids repeating a display name that is the resource key itself.
func nameAndPath(name, key string) string {
	if name == "" || name == key {
		return key
	}
	return fmt.Sprintf("%s (%s)", name, key)
}

func commitLine(r *runs.Run) string {
	line := format.SHA(r.SHA)
	switch {
	case r.Tag != "" && r.Branch != "":
		line += " on " + r.Branch + ", tag " + r.Tag
	case r.Tag != "":
		line += " (tag " + r.Tag + ")"
	case r.Branch != "":
		line += " on " + r.Branch
	}
	return line
}

// runCounts answers the question a green run raises when a gate still refuses it,
// by the same rule the run page and the landing gate use.
func runCounts(r *runs.Run, acl *access.ACL, att *runs.Attestation) (bool, string) {
	switch {
	case r.Status != runs.StatusSuccess:
		return false, "only a successful run counts as a check"
	case att == nil:
		return false, "this run has no record of who reported it"
	case acl != nil && !acl.CanReport(att.Signer):
		return false, fmt.Sprintf("%s is not a runner for this repository", att.Signer)
	default:
		return true, ""
	}
}

// dash turns the "-" placeholder into the empty string a filter means by "unset".
func dash(v string) string {
	v = strings.TrimSpace(v)
	if v == "-" {
		return ""
	}
	return v
}

func isHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
