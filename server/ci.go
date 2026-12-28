package server

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/core/id"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/images"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/audit"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

// spoolInterval is how often the push spool is read. A spool entry is a file, and
// an idle instance pays one directory read for it; a quarter of a second is the
// difference between a push landing and its first job appearing for a reader who
// just pushed.
const spoolInterval = 250 * time.Millisecond

// watchSpool turns accepted pushes into queued CI runs.
//
// The hook cannot write to the database — it runs inside a push and must not hold
// a lock or fail a commit — so it drops one file per ref update and this loop
// consumes them. Ingestion is idempotent: a spool file read twice enqueues the
// same (repo, ref, sha, workflow, job) once, because the queue has a unique index
// on exactly that tuple.
func (s *Server) watchSpool(ctx context.Context) {
	t := time.NewTicker(spoolInterval)
	defer t.Stop()
	for {
		s.drainSpool()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// drainSpool enqueues every entry in the spool and clears it. Startup runs it
// before the first tick, so a restart picks up a push that landed while the
// instance was stopped without waiting for the loop.
func (s *Server) drainSpool() {
	entries, err := runs.Next(s.Cfg.SpoolDir())
	if err != nil {
		s.Log.Warn("ci: cannot read the push spool", "err", err)
		return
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

// queueOutcome is what one queue pass did beyond the count of new runs: the
// structural problems that stopped the whole pass and the per-job resolution
// failures that skipped individual jobs. needsActor records that a remote image
// could not be resolved because the caller supplied no authenticated identity;
// reconciliation holds the ref cursor rather than treating that as permanent.
type queueOutcome struct {
	queued     int
	unresolved []string
	needsActor bool
}

// enqueue creates one run per job of every workflow that matches the pushed branch
// or tag, pinned to the commit and the workflow blob that were pushed.
//
// A tag push is a release build: the tag names what is being released, so a workflow
// opts into it with on.push.tags. A tag has no branch, and a branch has no tag, which
// is why the two are carried separately rather than as one "ref".
func (s *Server) enqueue(ev runs.Event) queueOutcome {
	if ev.Ref == metadata.Ref {
		s.processMetadataRange(ev.Repo, ev.Old, ev.New)
		return queueOutcome{}
	}
	var branch, tag string
	switch {
	case strings.HasPrefix(ev.Ref, "refs/heads/"):
		branch = strings.TrimPrefix(ev.Ref, "refs/heads/")
	case strings.HasPrefix(ev.Ref, "refs/tags/"):
		tag = strings.TrimPrefix(ev.Ref, "refs/tags/")
	default:
		return queueOutcome{} // the metadata ref(s) and refs/vole/* do not run CI
	}
	if ev.New == "" || strings.HasPrefix(ev.New, "0000000000000000000000000000000000000000") {
		return queueOutcome{} // a deletion
	}
	// A contributor branch is untrusted code. It does not reach a runner until a
	// writer has allowed this exact tip; the approval is keyed by SHA, so a new
	// push is a new decision. This check covers both the spool and reconciliation.
	if _, contributorBranch := access.ContributorRefName(ev.Ref); contributorBranch {
		allowed, err := s.Runs.CIAllowed(ev.Repo, ev.Ref, ev.New)
		if err != nil {
			s.Log.Warn("ci: cannot read contributor approval", "repo", ev.Repo, "ref", ev.Ref, "err", err)
			return queueOutcome{}
		}
		if !allowed {
			s.Log.Debug("ci: contributor branch is waiting for a maintainer to allow it", "repo", ev.Repo, "ref", ev.Ref)
			return queueOutcome{}
		}
	}
	m, err := s.Repos.Open(ev.Repo)
	if err != nil {
		s.Log.Warn("ci: cannot open the pushed repository", "repo", ev.Repo, "err", err)
		return queueOutcome{}
	}
	// Trust the ref, not the spool: a push that lost a race may have left an event
	// whose new object never became the tip. For a tag that object is the tag, so the
	// comparison is against the raw ref, not the commit it peels to.
	tip, err := m.Git().RevParseRaw(ev.Ref)
	if err != nil || tip != ev.New {
		s.Log.Debug("ci: skipping a spool entry whose ref has moved", "repo", ev.Repo, "ref", ev.Ref)
		return queueOutcome{}
	}
	// A run checks out a commit; a tag object is not one.
	commit, err := m.Git().RevParse(ev.Ref)
	if err != nil || commit == "" {
		s.Log.Warn("ci: cannot resolve the pushed ref to a commit", "repo", ev.Repo, "ref", ev.Ref, "err", err)
		return queueOutcome{}
	}
	annotated := false
	if tag != "" {
		if kind, err := m.Git().ObjectType(ev.Ref); err == nil {
			annotated = kind == "tag"
		}
	}
	changed, err := changedPaths(m.Git(), ev.Old, commit)
	if err != nil {
		s.Log.Warn("ci: cannot read the paths a push changed", "repo", ev.Repo, "ref", ev.Ref, "err", err)
		return queueOutcome{}
	}
	return s.queueWithOutcome(m, ev.Repo, queueSpec{
		ref: ev.Ref, branch: branch, tag: tag, commit: commit, annotated: annotated,
		deployPages: true, push: true, cancelSuperseded: true,
		trigger: "push", action: "pushed", changed: changed, actor: ev.Actor,
	})
}

// queueSpec is one request to queue the jobs a commit owes. A push and an event
// differ in what selects a workflow and in the event pinned with each run; nothing
// else about a run depends on how it was requested.
type queueSpec struct {
	ref       string
	branch    string
	tag       string
	commit    string
	annotated bool
	// deployPages says whether a job that declares pages publishes the site. A push
	// does; a combined result does not, and a metadata event does only on its base
	// branch.
	deployPages bool
	// push selects push triggers (branch, tag, path filters). When false, trigger,
	// action and event select an event trigger.
	push    bool
	trigger string
	action  string
	// workflow, when set, pins a manual dispatch to one workflow path. An event
	// otherwise applies to every workflow that declares that trigger, which is
	// what a pushed commit or a collaboration event owes.
	workflow string
	// event carries the filters a non-push trigger is evaluated against. Kind and
	// Action are filled from trigger and action in queue, so a caller only supplies
	// what the event payload says about its body, sender and assignees.
	event      ci.EventContext
	payload    string
	occurrence string
	// subject is the entity whose event queued these runs: a change request, an
	// issue, or one comment. Empty for a push, schedule, or manual dispatch. batch
	// lists every occurrence this event queues, so its own actions do not supersede
	// each other while an older event for the same subject is retired. entity and
	// commentID break a comment subject into the entity it belongs to and the comment
	// id, which are the values concurrency selectors resolve against.
	subject          string
	entity           string
	commentID        string
	batch            []string
	changed          []string
	cancelSuperseded bool
	// triggerRun is the producer run for a workflow_run trigger. It is pinned on
	// the consumer so a `from: run` input resolves to the successful triggering run.
	triggerRun string
	// actor is the authenticated account whose action queued this run.
	// Cross-repository image references are resolved with its read access; empty
	// means anonymous, which can only read public source repositories. Event
	// triggers deliberately leave this empty because their payload sender is not
	// authenticated.
	actor string
}

// imageResolver returns a cross-repository image resolver acting as actor.
func (s *Server) imageResolver(actor string) ci.ImageResolver {
	return images.Resolver{
		Repos: s.Repos, Actor: actor,
		IsAdmin: func(name string) bool { return s.Identity != nil && s.Identity.IsAdmin(name) },
	}
}

// queue pins and enqueues the jobs a commit owes. The callers are a push, the
// combined-result reconciler, and the event triggers; they differ in what selects a
// workflow and in the event pinned with the run.
func (s *Server) queue(m *repo.Meta, repoName string, spec queueSpec) int {
	return s.queueWithOutcome(m, repoName, spec).queued
}

func (s *Server) queueWithOutcome(m *repo.Meta, repoName string, spec queueSpec) queueOutcome {
	wfs, problems := ci.AtWithResolver(m.Git(), spec.commit, s.imageResolver(spec.actor))
	s.Log.Debug("ci: examined commit", "repo", repoName, "ref", spec.ref, "commit", spec.commit, "workflows", len(wfs), "problems", len(problems))
	out := queueOutcome{}
	if len(problems) > 0 {
		// Structural validation is still fatal: pre-receive rejects it, so reaching
		// here means the tree itself is broken. Resolution failures are per job and
		// handled below so one bad remote source cannot suppress unrelated CI.
		s.Log.Warn("ci: workflows in a pushed commit do not validate", "repo", repoName,
			"problems", strings.Join(problems, "; "))
		return out
	}
	// What this event owes: one run per job of every workflow that applies to it. The
	// list is built before anything is queued, because an event that owes nothing must
	// not cancel the previous tip's builds. A job's runs-on labels travel beside the
	// run rather than inside it: they are lease policy, and Enqueue takes them as its
	// own argument so a caller holding the job cannot forget them.
	type owedRun struct {
		run    runs.Run
		labels []string
	}
	var owing []owedRun
	for _, wf := range wfs {
		if spec.workflow != "" && wf.Path != spec.workflow {
			continue
		}
		if spec.push {
			if !wf.AppliesToPush(spec.branch, spec.tag, spec.changed) {
				continue
			}
		} else {
			event := spec.event
			event.Kind = spec.trigger
			event.Action = spec.action
			if !wf.AppliesToEvent(event) {
				continue
			}
		}
		for _, job := range wf.Jobs {
			if job.ImageError != "" {
				out.unresolved = append(out.unresolved, job.ImageError)
				if spec.actor == "" {
					out.needsActor = true
				}
				s.Log.Warn("ci: skipping job with an unresolved image reference",
					"repo", repoName, "ref", spec.ref, "workflow", wf.Path, "job", job.ID,
					"problem", job.ImageError)
				continue
			}
			site := ""
			if spec.deployPages {
				site = pagesPath(job)
			}
			covPath, covFormat := coverageDecl(job)
			// A landing lands the combined result's own commit, so this tree, this
			// workflow and this job are what already ran for this branch before it
			// landed. Queueing them again spends the work twice and shows one commit
			// twice in the run list.
			//
			// Only a push to the branch itself: a tag is a release build of its own, an
			// event run is a new occurrence of it, and the candidate's own run is the
			// one being reused. The exception is a job that deploys the site — a
			// combined result never deploys — because that run is different work.
			if spec.push && spec.ref == "refs/heads/"+spec.branch && site == "" {
				passed, err := s.Runs.CombinedResultPassed(repoName, spec.branch, spec.commit, wf.Path, job.ID)
				if err != nil {
					s.Log.Warn("ci: cannot tell whether a combined result already ran a job",
						"repo", repoName, "job", job.ID, "err", err)
				} else if passed {
					s.Log.Info("ci: not queueing a job the combined result already passed",
						"repo", repoName, "job", job.ID, "sha", spec.commit[:8])
					continue
				}
			}
			concurrency := job.Concurrency
			if concurrency == nil {
				concurrency = wf.Concurrency
			}
			concurrencyGroup, concurrencyPolicy, concurrencyScope := "", "", ""
			concurrencyCancel := false
			if concurrency != nil {
				key, err := concurrency.Resolve(ci.ConcurrencyContext{
					Ref: spec.ref, Branch: spec.branch, Workflow: wf.Path, Job: job.ID,
					Trigger: spec.trigger, Subject: spec.subject, Entity: spec.entity,
					CommentID: spec.commentID, TriggerRun: spec.triggerRun,
				})
				if err != nil {
					s.Log.Warn("ci: cannot resolve a concurrency group", "repo", repoName,
						"workflow", wf.Path, "job", job.ID, "err", err)
					continue
				}
				concurrencyGroup, concurrencyPolicy = key, concurrency.Policy
				concurrencyCancel = concurrency.CancelInProgress
				concurrencyScope = ci.ConcurrencyScopeWorkflow
				if job.Concurrency != nil {
					concurrencyScope = ci.ConcurrencyScopeJob
				}
			}
			retryMax := 0
			var retryBackoff time.Duration
			if job.Retry != nil {
				retryMax = job.Retry.MaxAttempts
				retryBackoff = job.Retry.Backoff
			}
			run := runs.Run{
				Repo:                        repoName,
				Ref:                         spec.ref,
				Branch:                      spec.branch,
				Tag:                         spec.tag,
				TagAnnotated:                spec.annotated,
				SHA:                         spec.commit,
				Workflow:                    wf.Path,
				WorkflowSHA:                 wf.BlobSHA,
				WorkflowName:                wf.Name,
				WorkflowDescription:         wf.Description,
				Trigger:                     spec.trigger,
				TriggerAction:               spec.action,
				EventPayload:                spec.payload,
				Occurrence:                  spec.occurrence,
				Subject:                     spec.subject,
				Job:                         job.ID,
				JobName:                     job.Name,
				JobDescription:              job.Description,
				Steps:                       steps(job),
				Image:                       job.Image,
				ImageFile:                   job.ImageFile,
				ImageDefinition:             job.ImageDefinition,
				ImageSHA:                    job.ImageSHA,
				ImageRepo:                   job.ImageRepo,
				ImagePath:                   job.ImagePath,
				ImageRef:                    job.ImageRef,
				Platform:                    job.Platform,
				Architecture:                job.Architecture,
				Artifacts:                   artifactPaths(job),
				ArtifactDecls:               artifactDecls(job),
				Needs:                       job.Needs,
				Inputs:                      inputDecls(job),
				Secrets:                     job.Secrets,
				Env:                         job.Env,
				Network:                     job.Network,
				Timeout:                     durationText(job.Timeout),
				RetryMaxAttempts:            retryMax,
				RetryBackoff:                retryBackoff,
				Bot:                         job.Bot,
				ReleaseArtifacts:            releasePaths(job),
				PagesPath:                   site,
				CoveragePath:                covPath,
				CoverageFormat:              covFormat,
				TriggerRunID:                spec.triggerRun,
				ConcurrencyGroup:            concurrencyGroup,
				ConcurrencyPolicy:           concurrencyPolicy,
				ConcurrencyScope:            concurrencyScope,
				ConcurrencyCancelInProgress: concurrencyCancel,
				NonInterruptible:            !job.Interruptible,
				Created:                     time.Now().UTC(),
			}
			run.ID, _ = id.New(time.Now())
			owing = append(owing, owedRun{run: run, labels: job.Labels})
		}
	}
	if len(owing) == 0 {
		return out
	}
	// An event supersedes by subject rather than by ref: a newer change, issue, or
	// comment event retires the queued runs of the event it replaced, while another
	// change request's queue on the same base branch is untouched. Only queued rows are
	// canceled; a handler that has started finishes.
	if spec.subject != "" {
		if n, err := s.Runs.CancelSupersededEvents(repoName, spec.trigger, spec.subject, spec.batch, time.Now().UTC()); err != nil {
			s.Log.Warn("ci: cannot cancel superseded event runs", "repo", repoName,
				"trigger", spec.trigger, "subject", spec.subject, "err", err)
		} else if n > 0 {
			s.Log.Info("ci: canceled superseded event runs", "repo", repoName,
				"trigger", spec.trigger, "subject", spec.subject, "runs", n)
		}
	}
	// A newer tip supersedes the runs of the older one: pushing twice in a minute must
	// not build the first commit twice. A queued job is canceled; a running one is
	// asked to stop, because the commit it is building is no longer what the ref means.
	// The cancellation is logged because a run that stopped for a reason nobody can
	// find is the same as a run that vanished. A candidate ref names one commit, so
	// this is a no-op for combined results.
	if spec.cancelSuperseded {
		if n, err := s.Runs.CancelSuperseded(repoName, spec.ref, spec.commit, time.Now().UTC()); err != nil {
			s.Log.Warn("ci: cannot cancel superseded runs", "repo", repoName, "ref", spec.ref, "err", err)
		} else if n > 0 {
			s.Log.Info("ci: canceled superseded runs", "repo", repoName, "ref", spec.ref, "runs", n)
		}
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
			s.Log.Info("ci: queued", "repo", repoName, "job", run.Job, "sha", run.SHA[:8], "run", run.ID, "trigger", run.Trigger)
		}
	}
	out.queued = queued
	return out
}

// changedPaths lists the paths a ref update touched. A new ref has no old tree, so
// every path in the new commit is new; an existing ref is compared tree to tree, so
// a force-push is measured by what actually differs.
func changedPaths(g *git.Repo, old, new string) ([]string, error) {
	if new == "" || new == git.ZeroSHA {
		return nil, nil
	}
	if old == "" || old == git.ZeroSHA {
		entries, err := g.LsTreeR(new)
		if err != nil {
			return nil, err
		}
		paths := make([]string, 0, len(entries))
		for _, entry := range entries {
			paths = append(paths, entry.Name)
		}
		return paths, nil
	}
	status, err := g.DiffStatus(old, new)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(status))
	for p := range status {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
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
// push (a crash between the two, a full disk), and the run rows can be removed while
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
			event := runs.Event{
				Repo: m.Name, Ref: ref, Old: cursors[ref], New: tip,
				At: now.Format(time.RFC3339Nano),
			}
			out := s.enqueue(event)
			// Reconciliation has no spool identity. When a job needs an
			// authenticated reader and none was supplied, recover the pushing
			// account from the durable push log and retry. If it cannot be
			// recovered, leave the cursor where it is rather than permanently
			// skipping the private-source jobs.
			if out.needsActor && event.Actor == "" {
				if actor := s.pushActorFromAudit(m.Name, ref, tip); actor != "" {
					event.Actor = actor
					out = s.enqueue(event)
				}
			}
			if out.needsActor {
				s.Log.Warn("ci: leaving a ref cursor unadvanced because image resolution needs the pushing account",
					"repo", m.Name, "ref", ref, "sha", tip,
					"problems", strings.Join(out.unresolved, "; "))
				continue
			}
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

// pushActorFromAudit recovers the authenticated account that pushed a ref to a
// commit, from the append-only push log. Reconciliation uses it when the spool entry
// carrying the same identity was lost and the ref's workflows reference a private
// image source. The newest matching push wins; a missing log simply returns "".
func (s *Server) pushActorFromAudit(repo, ref, sha string) string {
	if s.Cfg == nil {
		return ""
	}
	path := s.Cfg.AuditLog()
	if path == "" {
		return ""
	}
	prefix := ref + " "
	suffix := " -> " + format.SHA(sha)
	const page = 256
	for offset := 0; ; {
		entries, more, err := audit.Tail(path, offset, page)
		if err != nil || len(entries) == 0 {
			return ""
		}
		for _, e := range entries {
			if e.Action == "push" && e.Subject == repo &&
				strings.HasPrefix(e.Detail, prefix) && strings.HasSuffix(e.Detail, suffix) {
				if e.Actor != "" && e.Actor != "-" {
					return e.Actor
				}
			}
		}
		if !more {
			return ""
		}
		offset += len(entries)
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
		out = append(out, runs.Step{Name: st.Name, Run: st.Run, Timeout: durationText(st.Timeout)})
	}
	return out
}

// durationText is how a pinned timeout is stored: empty when nothing was declared,
// otherwise the duration the reader wrote. Empty is what the runner reads as "no
// opinion", which is different from a timeout of zero.
func durationText(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return d.String()
}

// artifactDecls pins the full artifact declarations (name, path, release) into the
// queued run. ArtifactPaths remains the derived pattern list for compatibility and
// existing run views.
func artifactDecls(job ci.Job) []runs.ArtifactDecl {
	out := make([]runs.ArtifactDecl, 0, len(job.Artifacts))
	for _, a := range job.Artifacts {
		out = append(out, runs.ArtifactDecl{Name: a.Name, Path: a.Path, Release: a.Release})
	}
	return out
}

// inputDecls pins the artifact inputs a job declared into the queued run.
func inputDecls(job ci.Job) []runs.Input {
	out := make([]runs.Input, 0, len(job.Inputs))
	for _, in := range job.Inputs {
		out = append(out, runs.Input{Artifact: in.Artifact, From: in.From, Path: in.Path})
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

// coverageDecl pins the declared report path and format into the queued run.
func coverageDecl(job ci.Job) (path, format string) {
	if job.Coverage == nil {
		return "", ""
	}
	return job.Coverage.Path, job.Coverage.Format
}

// leaseSweep is how often expired leases are looked for. A runner that died is
// only visible as an expiry, so the sweep is the lag before its job is requeued:
// a quarter of the lease keeps that in proportion, and the default minute-long
// lease stays on the five seconds the janitor has always used.
func leaseSweep(lease time.Duration) time.Duration {
	interval := lease / 4
	if interval > 5*time.Second {
		return 5 * time.Second
	}
	if interval < 100*time.Millisecond {
		return 100 * time.Millisecond
	}
	return interval
}

// watchLeases hands jobs from dead runners back to the queue.
func (s *Server) watchLeases(ctx context.Context) {
	t := time.NewTicker(leaseSweep(s.Cfg.Lease()))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			back, stopped, failed, err := s.Runs.RequeueExpired(time.Now().UTC())
			if err != nil {
				s.Log.Warn("ci: cannot requeue expired leases", "err", err)
				continue
			}
			if back > 0 || stopped > 0 || failed > 0 {
				s.Log.Warn(fmt.Sprintf("ci: %d job(s) returned to the queue, %d canceled while stopped, %d failed after %d attempts",
					back, stopped, failed, runs.MaxAttempts))
			}
			// A run whose runner disappeared never sends a finish, so the key it was
			// given is ended by its expiry. Sweeping here keeps the rows bounded and
			// means a credential that is refused is not still sitting in the table.
			if dropped, err := s.Runs.ExpiredCredentials(time.Now().UTC()); err != nil {
				s.Log.Warn("ci: cannot sweep expired run credentials", "err", err)
			} else if dropped > 0 {
				s.Log.Info("ci: swept expired run credentials", "credentials", dropped)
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
	owner, ok := access.ContributorRefName(ref)
	if !ok {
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
	// The branch was pushed by its owner, not by the maintainer clicking Allow CI.
	// Resolving a referenced image with the approver's access would let contributor
	// workflow code probe or read private repositories the approver can see, so the
	// branch-tip event keeps the push attribution: the contributor branch owner.
	// (The approver is still recorded on the allow decision above.)
	s.enqueue(runs.Event{Repo: repo, Ref: ref, New: sha, At: now.Format(time.RFC3339Nano), Actor: owner})
	return nil
}
