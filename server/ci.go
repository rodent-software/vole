package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rodent-software/vole/ci"
	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/id"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

// watchSpool turns accepted pushes into queued CI runs.
//
// The hook cannot write to the database — it runs inside a push and must not hold
// a lock or fail a commit — so it drops one file per ref update and this loop
// consumes them. Ingestion is idempotent: a spool file read twice enqueues the
// same (repo, ref, sha, workflow, job) once, because the queue has a unique index
// on exactly that tuple.
func (s *Server) watchSpool(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			entries, err := runs.Next(s.Cfg.SpoolDir())
			if err != nil {
				s.Log.Warn("ci: cannot read the push spool", "err", err)
				continue
			}
			for _, e := range entries {
				if e.Err != nil {
					s.Log.Warn("ci: dropping an unreadable spool entry", "path", e.Path, "err", e.Err)
				} else {
					s.enqueue(e.Event)
				}
				if err := runs.Done(e.Path); err != nil {
					s.Log.Warn("ci: cannot clear a spool entry", "path", e.Path, "err", err)
				}
			}
		}
	}
}

// enqueue creates one run per job of every workflow that matches the pushed branch
// or tag, pinned to the commit and the workflow blob that were pushed.
//
// A tag push is a release build: the tag names what is being released, so a workflow
// opts into it with on.push.tags. A tag has no branch, and a branch has no tag, which
// is why the two are carried separately rather than as one "ref".
func (s *Server) enqueue(ev runs.Event) {
	var branch, tag string
	switch {
	case strings.HasPrefix(ev.Ref, "refs/heads/"):
		branch = strings.TrimPrefix(ev.Ref, "refs/heads/")
	case strings.HasPrefix(ev.Ref, "refs/tags/"):
		tag = strings.TrimPrefix(ev.Ref, "refs/tags/")
	default:
		return // the metadata ref(s) and refs/vole/* do not run CI
	}
	if ev.New == "" || strings.HasPrefix(ev.New, "0000000000000000000000000000000000000000") {
		return // a deletion
	}
	// A contributor branch is untrusted code. It does not reach a runner until a
	// writer has allowed this exact tip; the approval is keyed by SHA, so a new
	// push is a new decision. This check covers both the spool and reconciliation.
	if _, contributorBranch := access.ContributorRefName(ev.Ref); contributorBranch {
		allowed, err := s.Runs.CIAllowed(ev.Repo, ev.Ref, ev.New)
		if err != nil {
			s.Log.Warn("ci: cannot read contributor approval", "repo", ev.Repo, "ref", ev.Ref, "err", err)
			return
		}
		if !allowed {
			s.Log.Debug("ci: contributor branch is waiting for a maintainer to allow it", "repo", ev.Repo, "ref", ev.Ref)
			return
		}
	}
	m, err := s.Repos.Open(ev.Repo)
	if err != nil {
		s.Log.Warn("ci: cannot open the pushed repository", "repo", ev.Repo, "err", err)
		return
	}
	// Trust the ref, not the spool: a push that lost a race may have left an event
	// whose new object never became the tip. For a tag that object is the tag, so the
	// comparison is against the raw ref, not the commit it peels to.
	tip, err := m.Git().RevParseRaw(ev.Ref)
	if err != nil || tip != ev.New {
		s.Log.Debug("ci: skipping a spool entry whose ref has moved", "repo", ev.Repo, "ref", ev.Ref)
		return
	}
	// A run checks out a commit; a tag object is not one.
	commit, err := m.Git().RevParse(ev.Ref)
	if err != nil || commit == "" {
		s.Log.Warn("ci: cannot resolve the pushed ref to a commit", "repo", ev.Repo, "ref", ev.Ref, "err", err)
		return
	}
	annotated := false
	if tag != "" {
		if kind, err := m.Git().ObjectType(ev.Ref); err == nil {
			annotated = kind == "tag"
		}
	}
	s.queue(m, ev.Repo, ev.Ref, branch, tag, commit, annotated, true)
}

// queue pins and enqueues the jobs a commit owes. The two callers are a push and the
// combined-result reconciler; they differ in the branch a workflow filter sees, in
// whether a tag makes this a release, and in whether the job may deploy the site.
// Nothing else about a run depends on how it was requested.
func (s *Server) queue(m *repo.Meta, repoName, ref, branch, tag, commit string, annotated, deployPages bool) int {
	wfs, problems := ci.At(m.Git(), commit)
	s.Log.Debug("ci: examined commit", "repo", repoName, "ref", ref, "commit", commit, "workflows", len(wfs), "problems", len(problems))
	if len(problems) > 0 {
		// pre-receive rejects these, so reaching here means a workflow was already
		// broken: queue nothing rather than guess.
		s.Log.Warn("ci: workflows in a pushed commit do not validate", "repo", repoName, "problems", len(problems))
		return 0
	}
	// What this push owes: one run per job of every workflow that applies to it. The
	// list is built before anything is queued, because a push that owes nothing must
	// not cancel the previous tip's builds. A job's runs-on labels travel beside the
	// run rather than inside it: they are lease policy, and Enqueue takes them as its
	// own argument so a caller holding the job cannot forget them.
	type owedRun struct {
		run    runs.Run
		labels []string
	}
	var owing []owedRun
	for _, wf := range wfs {
		switch {
		case branch != "" && !wf.Applies(branch):
			continue
		case tag != "" && !wf.AppliesToTag(tag):
			continue
		}
		for _, job := range wf.Jobs {
			site := ""
			if deployPages {
				site = pagesPath(job)
			}
			run := runs.Run{
				Repo:                repoName,
				Ref:                 ref,
				Branch:              branch,
				Tag:                 tag,
				TagAnnotated:        annotated,
				SHA:                 commit,
				Workflow:            wf.Path,
				WorkflowSHA:         wf.BlobSHA,
				WorkflowName:        wf.Name,
				WorkflowDescription: wf.Description,
				Job:                 job.ID,
				JobName:             job.Name,
				JobDescription:      job.Description,
				Steps:               steps(job),
				Image:               job.Image,
				ImageFile:           job.ImageFile,
				ImageDefinition:     job.ImageDefinition,
				ImageSHA:            job.ImageSHA,
				Artifacts:           artifactPaths(job),
				Env:                 job.Env,
				ReleaseArtifacts:    releasePaths(job),
				PagesPath:           site,
				Created:             time.Now().UTC(),
			}
			run.ID, _ = id.New(time.Now())
			owing = append(owing, owedRun{run: run, labels: job.Labels})
		}
	}
	if len(owing) == 0 {
		return 0
	}
	// A newer tip supersedes the queued builds of the older one: pushing twice in a
	// minute must not build the first commit twice. Running jobs are left alone, and
	// the cancellation is logged because a run that stopped for a reason nobody can
	// find is the same as a run that vanished. A candidate ref names one commit, so
	// this is a no-op for combined results; the cancellation that matters there is
	// the stale-ref cleanup.
	if n, err := s.Runs.CancelSuperseded(repoName, ref, commit, time.Now().UTC()); err != nil {
		s.Log.Warn("ci: cannot cancel superseded runs", "repo", repoName, "ref", ref, "err", err)
	} else if n > 0 {
		s.Log.Info("ci: canceled superseded runs", "repo", repoName, "ref", ref, "runs", n)
	}
	queued := 0
	for _, owed := range owing {
		run := owed.run
		created, err := s.Runs.Enqueue(run, owed.labels)
		if err != nil {
			s.Log.Warn("ci: cannot queue a run", "repo", repoName, "job", run.Job, "err", err)
			continue
		}
		if created {
			queued++
			s.Log.Info("ci: queued", "repo", repoName, "job", run.Job, "sha", run.SHA[:8], "run", run.ID)
		}
	}
	return queued
}

// reconcileSeconds is how often the queue is checked against the refs. The spool
// delivers a push in well under a second; this is the safety net that makes the
// promise eventually true when the spool file was never written.
const reconcileSeconds = 30

// watchRefs reconciles the queue from the refs once at startup and then on a timer.
// The startup pass is why a queue that was deleted comes back without a 30-second
// blind spot.
func (s *Server) watchRefs(ctx context.Context) {
	s.reconcileRefs()
	t := time.NewTicker(reconcileSeconds * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.reconcileRefs()
		}
	}
}

// reconcileRefs queues work for every ref whose tip the queue has never seen.
//
// It is what makes the spool a latency optimisation instead of a promise. The hook
// runs after the refs move and may fail to write its spool file without failing the
// push (a crash between the two, a full disk), and `runs.db` can be deleted while
// jobs are queued. Both are answered the same way: a ref tip is the durable
// statement that a commit is live, so a tip no cursor has recorded is work owed.
//
// The trade is explicit: a tip nothing has ever recorded is queued, which includes
// every branch of an instance whose queue was emptied. The unique index stops a tip
// that already ran from running again once its row is restored from the records on
// the metadata branch, and `vole admin index rebuild` restores exactly that.
func (s *Server) reconcileRefs() {
	repos, err := s.Repos.List()
	if err != nil {
		s.Log.Warn("ci: cannot list repositories to reconcile", "err", err)
		return
	}
	now := time.Now().UTC()
	reconciled := 0
	for _, m := range repos {
		cursors, err := s.Runs.Cursors(m.Name)
		if err != nil {
			s.Log.Warn("ci: cannot read ref cursors", "repo", m.Name, "err", err)
			continue
		}
		refs, err := m.Git().ListRefs("refs/")
		if err != nil {
			s.Log.Warn("ci: cannot list refs", "repo", m.Name, "err", err)
			continue
		}
		for ref, tip := range refs {
			// The metadata branch carries human-authored entities and run records; the
			// runner's own push of a record must not queue a build of the tool's data.
			if ref == metadata.Ref {
				continue
			}
			if !strings.HasPrefix(ref, "refs/heads/") && !strings.HasPrefix(ref, "refs/tags/") {
				continue
			}
			if held, ok := cursors[ref]; ok && held == tip {
				continue
			}
			// A contributor tip without an approval is not owed. Leave the cursor
			// untouched: the allow action queues the tip, and if that enqueue hits a
			// transient error the next reconciliation can retry it.
			if _, contributorBranch := access.ContributorRefName(ref); contributorBranch {
				allowed, err := s.Runs.CIAllowed(m.Name, ref, tip)
				if err != nil {
					s.Log.Warn("ci: cannot read contributor approval", "repo", m.Name, "ref", ref, "err", err)
					continue
				}
				if !allowed {
					s.Log.Debug("ci: contributor branch is waiting for a maintainer to allow it", "repo", m.Name, "ref", ref)
					continue
				}
			}
			// enqueue re-checks the tip against the ref, so an event that raced with
			// another push is dropped there rather than trusted here.
			s.enqueue(runs.Event{
				Repo: m.Name, Ref: ref, Old: cursors[ref], New: tip,
				At: now.Format(time.RFC3339Nano),
			})
			// The cursor moves after the work is queued: it is a note that a tip was
			// handled, not a claim about work that is about to be attempted.
			if err := s.Runs.SetCursor(m.Name, ref, tip, now); err != nil {
				s.Log.Warn("ci: cannot record a ref cursor", "repo", m.Name, "ref", ref, "err", err)
			}
			reconciled++
		}
		for ref := range cursors {
			if _, ok := refs[ref]; !ok {
				if err := s.Runs.DropCursor(m.Name, ref); err != nil {
					s.Log.Warn("ci: cannot drop a stale cursor", "repo", m.Name, "ref", ref, "err", err)
				}
			}
		}
	}
	if reconciled > 0 {
		s.Log.Info("ci: reconciled refs with the queue", "refs", reconciled)
	}
}

// releasePaths picks the patterns that also publish to the tag's release.
func releasePaths(job ci.Job) []string {
	var out []string
	for _, a := range job.Artifacts {
		if a.Release {
			out = append(out, a.Path)
		}
	}
	return out
}

func steps(job ci.Job) []runs.Step {
	out := make([]runs.Step, 0, len(job.Steps))
	for _, st := range job.Steps {
		// The step list is pinned at enqueue time, so editing the workflow after the
		// push cannot change what an already-queued run executes.
		out = append(out, runs.Step{Name: st.Name, Run: st.Run, Timeout: st.Timeout.String()})
	}
	return out
}

// artifactPaths pins the declared patterns into the queued run, next to the pinned
// steps: a workflow edited after the push must not change what an already-queued
// run publishes.
func artifactPaths(job ci.Job) []string {
	out := make([]string, 0, len(job.Artifacts))
	for _, a := range job.Artifacts {
		out = append(out, a.Path)
	}
	return out
}

// pagesPath pins the site directory into the queued run, like the steps and the
// artifact patterns: a workflow edited afterwards must not change what a queued run
// publishes.
func pagesPath(job ci.Job) string {
	if job.Pages == nil {
		return ""
	}
	return job.Pages.Path
}

// watchLeases hands jobs from dead runners back to the queue.
func (s *Server) watchLeases(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			back, failed, err := s.Runs.RequeueExpired(time.Now().UTC())
			if err != nil {
				s.Log.Warn("ci: cannot requeue expired leases", "err", err)
				continue
			}
			if back > 0 || failed > 0 {
				s.Log.Warn(fmt.Sprintf("ci: %d job(s) returned to the queue, %d failed after %d attempts",
					back, failed, runs.MaxAttempts))
			}
			// Presence is not history: a runner that was killed leaves a row nothing
			// will ever refresh, so it is forgotten rather than shown as connected.
			if n, err := s.Runs.PruneSessions(time.Now().UTC().Add(-10 * time.Minute)); err != nil {
				s.Log.Warn("ci: cannot prune runner presence", "err", err)
			} else if n > 0 {
				s.Log.Debug("ci: forgot silent runners", "runners", n)
			}
		}
	}
}

// allowContributorCI is the queue-side half of the "Allow CI" button. The web has
// already checked that the approver has maintain access; this re-checks the ref is
// still the contributor branch tip that was approved, records the decision, and
// queues it. The approval is keyed by SHA, so the next push waits again.
func (s *Server) allowContributorCI(repo, ref, sha, approver string) error {
	if _, ok := access.ContributorRefName(ref); !ok {
		return fmt.Errorf("ci: %s is not a contributor branch", ref)
	}
	m, err := s.Repos.Open(repo)
	if err != nil {
		return err
	}
	tip, err := m.Git().RevParseRaw(ref)
	if err != nil || tip == "" {
		return fmt.Errorf("ci: contributor branch %s does not exist", ref)
	}
	if tip != sha {
		return fmt.Errorf("ci: %s moved; approve the new tip", ref)
	}
	now := time.Now().UTC()
	if err := s.Runs.AllowCI(repo, ref, sha, approver, now); err != nil {
		return err
	}
	// Reconciliation may already have recorded this tip while it was unapproved.
	// Dropping the cursor makes the next pass retry if enqueue hits a transient
	// error; enqueue is idempotent, so a successful pass costs only a second no-op.
	if err := s.Runs.DropCursor(repo, ref); err != nil {
		s.Log.Warn("ci: cannot clear a contributor ref cursor", "repo", repo, "ref", ref, "err", err)
	}
	s.enqueue(runs.Event{Repo: repo, Ref: ref, New: sha, At: now.Format(time.RFC3339Nano)})
	return nil
}
