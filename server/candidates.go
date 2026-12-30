package server

// Combined-result testing and merge-when-ready.
//
// A non-fast-forward landing writes a merge commit that exists nowhere until Vole
// makes it. This file makes that commit, publishes it under refs/vole/candidates/,
// and queues the workflows at that tree, so the thing that lands is the thing that
// was tested. The trigger policy is deliberately eager on pushes and conservative on
// base moves: a head is always tested, but a base move only retests requests
// somebody is reviewing or has already asked to land. That keeps abandoned work from
// costing a full CI run every time a branch moves.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/landing"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/audit"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

// candidateSeconds is how often open requests are examined for a combined result
// that is missing or stale. The queue is idempotent, so a pass that has nothing to
// do costs a ref read per request.
const candidateSeconds = 30

func (s *Server) watchCandidates(ctx context.Context) {
	s.reconcileCandidates()
	t := time.NewTicker(candidateSeconds * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.reconcileCandidates()
		}
	}
}

// reconcileCandidates publishes and queues the combined result for requests that
// are ready to be tested.
func (s *Server) reconcileCandidates() {
	repos, err := s.Repos.List()
	if err != nil {
		s.Log.Warn("ci: cannot list repositories for combined results", "err", err)
		return
	}
	now := time.Now().UTC()
	queued := 0
	for _, m := range repos {
		acl, err := m.ACL()
		if err != nil {
			s.Log.Warn("ci: cannot read access rules for combined results", "repo", m.Name, "err", err)
			continue
		}
		reqs, err := metadata.LoadRequests(m.Git(), metadata.Ref)
		if err != nil {
			s.Log.Warn("ci: cannot read change requests for combined results", "repo", m.Name, "err", err)
			continue
		}
		for _, req := range reqs {
			if req.State != "open" || req.Head == "" {
				// A closed or merged request has no landing to test. Its refs can go
				// once the runs that were using them have finished.
				s.clearRequestConflict(m.Name, req.ID)
				s.pruneCandidates(m, req, "")
				continue
			}
			s.reconcileRequestConflict(m, acl, req)
			if acl == nil || !acl.RequiresChecks() || !acl.IsProtected("refs/heads/"+req.Base) {
				continue
			}
			n, err := s.ensureRequestCandidate(m, acl, req, false, now)
			if err != nil {
				s.Log.Warn("ci: cannot test a combined result", "repo", m.Name, "request", req.ID, "err", err)
				continue
			}
			queued += n
		}
	}
	if queued > 0 {
		s.Log.Info("ci: queued combined results", "runs", queued)
	}
}

// ensureRequestCandidate makes sure the combined result for req is published and
// queued. force is for the caller that has just been asked to merge: it tests even
// when the base moved and the request has no approval yet, because the merger is
// waiting. It returns how many runs were newly queued.
func (s *Server) ensureRequestCandidate(m *repo.Meta, acl *access.ACL, req *metadata.Request, force bool, now time.Time) (int, error) {
	baseTip, err := m.Git().RevParse("refs/heads/" + req.Base)
	if err != nil {
		return 0, err
	}
	head, err := m.Git().RevParse(req.Head)
	if err != nil {
		return 0, err
	}
	if baseTip == "" || head == "" {
		return 0, nil
	}
	// Nothing to merge when the head is already in the base, or when the base is
	// already in the head: the first is a landing that happened, the second is a
	// fast-forward whose head checks are the ones that count.
	if landed, err := m.Git().IsAncestor(head, baseTip); err != nil {
		return 0, err
	} else if landed {
		s.pruneCandidates(m, req, "")
		return 0, nil
	}
	if ff, err := m.Git().IsAncestor(baseTip, head); err != nil {
		return 0, err
	} else if ff {
		s.pruneCandidates(m, req, "")
		return 0, nil
	}
	// With no workflow on either side there is no job a combined result could run.
	headChecks, err := landing.HasRequiredChecks(m.Git(), head, req.Base)
	if err != nil {
		return 0, err
	}
	baseChecks, err := landing.HasRequiredChecks(m.Git(), baseTip, req.Base)
	if err != nil {
		return 0, err
	}
	if !headChecks && !baseChecks {
		return 0, nil
	}

	refs, err := landing.CandidateRefs(m.Git(), req.ID)
	if err != nil {
		return 0, err
	}
	newHead := true
	for ref := range refs {
		if strings.HasSuffix(ref, "-"+head) {
			newHead = false
			break
		}
	}
	required := acl.RequiredApprovals()
	approved := required > 0 && req.CurrentApprovalsBy(acl.EligibleApprover) >= required
	armed, err := s.Runs.AutoMerge(m.Name, req.ID)
	if err != nil {
		return 0, err
	}
	if !force && !newHead && !approved && armed == nil {
		// The base moved under a request nobody is reviewing and nobody asked to
		// land. Its old result is stale, but spending a run on every such request
		// for every base move is worse than waiting for an approval or a Merge click.
		return 0, nil
	}
	runnable, err := s.headRunnable(m, req, head)
	if err != nil {
		return 0, err
	}
	if !runnable {
		s.Log.Debug("ci: combined result is waiting for the contributor head to be allowed",
			"repo", m.Name, "request", req.ID, "head", format.SHA(head))
		return 0, nil
	}

	cand, conflicts, err := landing.EnsureCandidate(m.Git(), req, baseTip, head)
	if err != nil {
		return 0, err
	}
	if len(conflicts) > 0 {
		return 0, nil // the page names the paths; a server does not resolve them
	}
	// Queueing again is idempotent and repairs a queue whose rows were deleted
	// without losing the ref. The changed paths are those of the landing itself, so
	// a path-filtered workflow is selected by what the merge actually touches.
	changed, err := changedPaths(m.Git(), baseTip, cand.SHA)
	if err != nil {
		s.Log.Warn("ci: cannot read a combined result's paths", "repo", m.Name, "request", req.ID, "err", err)
	}
	n := s.queue(m, m.Name, queueSpec{
		ref: cand.Ref, branch: req.Base, commit: cand.SHA, changed: changed,
		deployPages: false, push: true, trigger: "push", action: "combined",
	})
	// A combined result derived from a contributor head reuses that head's allow
	// decision. Recording it against the derived ref says both things the checklist
	// needs: which head was allowed, and which commit was built from it.
	if _, ok := access.ContributorRefName("refs/heads/" + req.HeadRef); ok {
		if approver, allowed, err := s.Runs.CIApprover(m.Name, "refs/heads/"+req.HeadRef, head); err != nil {
			s.Log.Warn("ci: cannot read the contributor approval", "repo", m.Name, "request", req.ID, "err", err)
		} else if allowed {
			if err := s.Runs.AllowCI(m.Name, cand.Ref, cand.SHA, approver, now); err != nil {
				s.Log.Warn("ci: cannot record the combined result allowance", "repo", m.Name, "request", req.ID, "err", err)
			}
		}
	}
	s.pruneCandidates(m, req, cand.Ref)
	return n, nil
}

// reconcileRequestConflict checks an open request against its current base and
// emits a change-request `conflicted` event when the pair does not merge cleanly.
// The check is remembered per base/head pair so the 30s reconciler loop does not
// queue the same conflict event forever; a new head or base re-checks the pair.
// The event occurrence is deterministic for the pair, and the queue is checked
// before emitting, so restarting the server does not replay conflicts for pairs
// that an earlier process already reported.
// It runs before the combined-result check because an unapproved request still
// needs its author to know the base moved under it.
func (s *Server) reconcileRequestConflict(m *repo.Meta, acl *access.ACL, req *metadata.Request) {
	baseTip, err := m.Git().RevParse("refs/heads/" + req.Base)
	if err != nil || baseTip == "" {
		return
	}
	head, err := m.Git().RevParse(req.Head)
	if err != nil || head == "" {
		return
	}
	if landed, err := m.Git().IsAncestor(head, baseTip); err == nil && landed {
		s.clearRequestConflict(m.Name, req.ID)
		return
	}
	if ff, err := m.Git().IsAncestor(baseTip, head); err == nil && ff {
		s.clearRequestConflict(m.Name, req.ID)
		return
	}
	key := m.Name + "/" + req.ID
	sig := baseTip + ":" + head
	s.conflictMu.Lock()
	if s.conflictSeen == nil {
		s.conflictSeen = map[string]string{}
	}
	if s.conflictSeen[key] == sig {
		s.conflictMu.Unlock()
		return
	}
	s.conflictMu.Unlock()
	occurrence := conflictOccurrence(req.ID, baseTip, head)
	seen, err := s.Runs.HasOccurrence(m.Name, occurrence)
	if err != nil {
		s.Log.Warn("ci: cannot check whether a conflict event was queued", "repo", m.Name, "request", req.ID, "err", err)
		return
	}
	if seen {
		s.markRequestConflictSeen(key, sig)
		return
	}
	_, conflicts, err := m.Git().MergeTree(baseTip, head)
	if err != nil {
		s.Log.Warn("ci: cannot check a change request for conflicts", "repo", m.Name, "request", req.ID, "err", err)
		return
	}
	s.markRequestConflictSeen(key, sig)
	if len(conflicts) == 0 {
		return
	}
	s.queueConflictEvent(m, acl, req, baseTip, head, conflicts)
}

func (s *Server) markRequestConflictSeen(key, sig string) {
	s.conflictMu.Lock()
	if s.conflictSeen == nil {
		s.conflictSeen = map[string]string{}
	}
	s.conflictSeen[key] = sig
	s.conflictMu.Unlock()
}

func (s *Server) clearRequestConflict(repoName, requestID string) {
	s.conflictMu.Lock()
	delete(s.conflictSeen, repoName+"/"+requestID)
	s.conflictMu.Unlock()
}

// headRunnable decides whether the head may be built at all. A contributor's code
// is only run after a maintainer allowed that exact tip; a trusted branch, or a
// commit reachable from one, is runnable without a second decision.
func (s *Server) headRunnable(m *repo.Meta, req *metadata.Request, head string) (bool, error) {
	if req.HeadRef != "" {
		ref := "refs/heads/" + req.HeadRef
		if _, ok := access.ContributorRefName(ref); ok {
			return s.Runs.CIAllowed(m.Name, ref, head)
		}
		// A normal branch is trusted, but only the head the branch can actually
		// reach. A request file that names a branch and an unrelated commit must not
		// borrow that branch's trust.
		tip, err := m.Git().RevParse(ref)
		if err != nil {
			return false, err
		}
		if tip == "" {
			return false, nil
		}
		if tip == head {
			return true, nil
		}
		return m.Git().IsAncestor(head, tip)
	}
	refs, err := m.Git().ListRefs("refs/heads/")
	if err != nil {
		return false, err
	}
	for ref, tip := range refs {
		if ref == metadata.Ref || ref == "" || tip == "" {
			continue
		}
		if _, contributor := access.ContributorRefName(ref); contributor {
			if tip == head {
				if allowed, err := s.Runs.CIAllowed(m.Name, ref, head); err != nil {
					return false, err
				} else if allowed {
					return true, nil
				}
			}
			continue
		}
		// A pinned commit that is already an ancestor of a normal branch is trusted
		// code. Equality covers a branch tip; the ancestor check covers a commit
		// pushed to a branch that has since moved.
		if tip == head {
			return true, nil
		}
		if ancestor, err := m.Git().IsAncestor(head, tip); err == nil && ancestor {
			return true, nil
		}
	}
	// The contributor branch may be gone while its allow record is not: the allow is
	// keyed by the commit, which is what lets a pinned request keep running.
	return s.Runs.CIAllowedAny(m.Name, head)
}

// pruneCandidates removes combined-result refs for one request except keep. A ref
// is kept while any of its runs is still queued or running: the runner fetches the
// commit by id, and deleting the ref underneath it would turn a queued job into a
// failure. Ref deletion is what makes the commit eligible for a later git gc.
func (s *Server) pruneCandidates(m *repo.Meta, req *metadata.Request, keep string) {
	refs, err := landing.CandidateRefs(m.Git(), req.ID)
	if err != nil {
		s.Log.Debug("ci: cannot list combined-result refs", "repo", m.Name, "request", req.ID, "err", err)
		return
	}
	for ref, sha := range refs {
		if ref == keep {
			continue
		}
		pending, err := s.Runs.HasPending(m.Name, sha)
		if err != nil {
			s.Log.Warn("ci: cannot check whether a combined result is still running", "repo", m.Name, "ref", ref, "err", err)
			continue
		}
		if pending {
			continue
		}
		if err := m.Git().DeleteRef(ref); err != nil {
			s.Log.Warn("ci: cannot remove a stale combined-result ref", "repo", m.Name, "ref", ref, "err", err)
		}
	}
}

// watchAutoMerges lands requests whose merger asked for "merge when ready" and
// whose combined result is green. Every pass re-runs the full gate: an armed row is
// a reason to look, never an authorisation to land.
//
// A pass also runs as soon as a run finishes, because the run that ended is often
// the combined result an armed request was waiting for: the ticker is the safety
// net, not the latency.
func (s *Server) watchAutoMerges(ctx context.Context) {
	s.landArmed()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.autoMergeWake:
		}
		s.landArmed()
	}
}

// wakeAutoMerge asks the landing loop to look now. It is called from the SSH
// session that stores a run's result, so it must never block: a pending wake is
// enough.
func (s *Server) wakeAutoMerge() {
	select {
	case s.autoMergeWake <- struct{}{}:
	default:
	}
}

func (s *Server) landArmed() {
	arms, err := s.Runs.AutoMerges()
	if err != nil {
		s.Log.Warn("ci: cannot read merge-when-ready requests", "err", err)
		return
	}
	for _, arm := range arms {
		s.landArmedOne(arm)
	}
}

func (s *Server) landArmedOne(arm runs.AutoMerge) {
	now := time.Now().UTC()
	m, err := s.Repos.Open(arm.Repo)
	if err != nil {
		s.disarm(arm, "repository is gone")
		return
	}
	req, err := metadata.GetRequest(m.Git(), arm.Request)
	if err != nil || !req.Open() {
		s.disarm(arm, "change is no longer open")
		return
	}
	acl, err := m.ACL()
	if err != nil || acl == nil || !acl.CanTriage(arm.Actor) {
		s.disarm(arm, "the merger no longer has permission to merge")
		return
	}
	gate := landing.Gate{
		Repo: m.Git(), Name: m.Name, ACL: acl, Actor: arm.Actor,
		Role:   acl.EffectiveRole(arm.Actor, s.Identity != nil && s.Identity.IsAdmin(arm.Actor)),
		Images: s.imageResolver(),
		Runs:   func() (*runs.Store, error) { return s.Runs, nil },
		Audit: func(action, actor, subject, detail string) {
			_ = audit.Append(s.Cfg.AuditLog(), audit.Record{
				Action: "auto." + action, Actor: actor, Subject: subject, Detail: detail,
			})
		},
	}
	// A merge request is a wait, not a one-shot: publish and queue the current
	// combined result before asking whether it is ready.
	if _, err := s.ensureRequestCandidate(m, acl, req, true, now); err != nil {
		s.Log.Warn("ci: cannot prepare an armed landing", "repo", m.Name, "request", req.ID, "err", err)
		return
	}
	plan, err := landing.Prepare(gate, req.ID, arm.Actor, now)
	if err != nil {
		s.Log.Warn("ci: cannot prepare an armed landing", "repo", m.Name, "request", req.ID, "err", err)
		return
	}
	switch {
	case len(plan.Conflicts) > 0:
		// The author has to decide how the two sides combine; the server must not.
		s.disarm(arm, "the branch conflicts with its base")
		return
	case plan.Blocked != "":
		// Without approvals there is no path to a landing, and retrying forever
		// would only hide that from the page.
		s.disarm(arm, plan.Blocked)
		return
	case len(plan.Gaps) > 0:
		if !plan.Pending {
			// A red combined result needs a change on the branch, and that change
			// needs a new approval. Waiting would hide that from the reader.
			s.disarm(arm, "the combined result failed")
		}
		return // still building; the page shows the state
	case !plan.Ready:
		return
	}
	res, err := landing.Land(gate, req.ID, arm.Actor, now)
	if err != nil {
		// A base move between Prepare and Land is the expected race: the next pass
		// tests the new combination and lands it. Every other refusal has already
		// been dealt with above, so leave the arm in place for one more look.
		s.Log.Info("ci: merge-when-ready is waiting", "repo", m.Name, "request", req.ID, "err", err)
		return
	}
	s.disarm(arm, "")
	if res != nil {
		s.Log.Info("ci: landed a merge-when-ready change", "repo", m.Name, "request", req.ID,
			"tip", format.SHA(res.NewTip), "actor", arm.Actor)
	}
}

func (s *Server) disarm(arm runs.AutoMerge, why string) {
	if err := s.Runs.DisarmAutoMerge(arm.Repo, arm.Request); err != nil {
		s.Log.Warn("ci: cannot clear merge-when-ready", "repo", arm.Repo, "request", arm.Request, "err", err)
		return
	}
	if why != "" {
		s.Log.Info("ci: merge-when-ready stopped", "repo", arm.Repo, "request", arm.Request, "reason", why)
	}
}

// ensureCandidateForWeb is the synchronous half the merge button uses: it publishes
// and queues the current combined result before the request is armed, so the first
// look does not wait for the next reconciler tick.
func (s *Server) ensureCandidateForWeb(repoName, requestID string) error {
	m, err := s.Repos.Open(repoName)
	if err != nil {
		return err
	}
	acl, err := m.ACL()
	if err != nil || acl == nil {
		return fmt.Errorf("cannot read access rules for %s", repoName)
	}
	req, err := metadata.GetRequest(m.Git(), requestID)
	if err != nil {
		return err
	}
	if !req.Open() {
		return nil
	}
	_, err = s.ensureRequestCandidate(m, acl, req, true, time.Now().UTC())
	return err
}
