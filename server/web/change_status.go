package web

// The change list's one status column.
//
// A change is not simply open or closed: it is waiting for a maintainer to allow
// CI, or for jobs to finish, or for a reviewer, or for the branch to be updated.
// The list says which of those it is, in one word, so a reader can tell what the
// next move is without opening every change.
//
// The answer is derived from facts a list can afford: the approvals it already
// counted, the runs recorded for the head commit, whether a contributor tip is
// still waiting to be allowed, and — only for a change that would otherwise read
// as ready — whether it still merges into its base. The full landing plan belongs
// to the detail page; nothing here moves a ref or queues a run.

import (
	"fmt"
	"sort"
	"strings"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/landing"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// changeStatus is what the list's Status column says about one row. Key styles
// the label, Label is the words, Icon is the glyph beside them, and Note is the
// tooltip that says why.
type changeStatus struct {
	Key   string
	Label string
	Icon  string
	Note  string
}

// changeChecks reduces the runs for one head commit to the two questions the
// status asks: is anything still running, and did anything fail.
type changeChecks struct {
	Pending bool
	Failed  bool
	// Broken says a run for this commit never started, so nothing was tested. It is
	// a wait with a note, not a failure: a machine that could not build must not make
	// a passing commit read as a failing one.
	Broken bool
}

// observe folds one run into the summary the status reads.
func (c *changeChecks) observe(status string) {
	switch status {
	case runs.StatusFailed, runs.StatusCanceled:
		c.Failed = true
	case runs.StatusQueued, runs.StatusRunning:
		c.Pending = true
	case runs.StatusError:
		c.Broken = true
	}
}

// changeChecksForRuns summarises the runs already loaded for the change page.
func changeChecksForRuns(list []*runs.Run) changeChecks {
	var checks changeChecks
	for _, run := range list {
		if run != nil {
			checks.observe(run.Status)
		}
	}
	return checks
}

// conflictChangeStatus is the single merge-conflict status. The detail panel shows
// it without enumerating paths: the files belong in the tree, not in the status.
func conflictChangeStatus(base string) changeStatus {
	return changeStatus{
		Key: "conflict", Label: "Merge conflict", Icon: "git-branch",
		Note: "This branch conflicts with " + branchName(base) + ". Rebase or merge it before landing.",
	}
}

// changeStatusFor picks the single status. The order is the order of the next
// move: a held CI run blocks everything, a failure is the author's turn, running
// jobs are only a wait, and review comes after the checks that inform it.
func changeStatusFor(state, base string, current, required int, checks changeChecks, ciHeld, conflictBase string) changeStatus {
	switch state {
	case "merged":
		return changeStatus{
			Key: "merged", Label: "Merged", Icon: "git-merge",
			Note: "This change has landed on " + branchName(base) + ".",
		}
	case "closed":
		return changeStatus{
			Key: "closed", Label: "Closed", Icon: "circle-x",
			Note: "This change was closed without merging.",
		}
	}
	if ciHeld != "" {
		return changeStatus{
			Key: "waiting", Label: "Waiting on CI approval", Icon: "play",
			Note: "CI is held until a maintainer allows " + ciHeld + " at this commit.",
		}
	}
	if checks.Failed {
		return changeStatus{
			Key: "failed", Label: "CI failed", Icon: "circle-x",
			Note: "A run for this commit failed. Pushing a fix starts a new review.",
		}
	}
	if checks.Broken {
		return changeStatus{
			Key: "waiting", Label: "CI could not run", Icon: "info",
			Note: "A runner could not start a job for this commit, so nothing was tested. " +
				"Re-run it once the machine can build; the commit is not what failed.",
		}
	}
	if checks.Pending {
		return changeStatus{
			Key: "waiting", Label: "Waiting on CI jobs", Icon: "activity",
			Note: "Checks for this commit are queued or running.",
		}
	}
	if current < required {
		return changeStatus{
			Key: "review", Label: "Waiting for review", Icon: "circle-dot",
			Note: fmt.Sprintf("%d of %d required approvals.", current, required),
		}
	}
	if conflictBase != "" {
		return conflictChangeStatus(conflictBase)
	}
	note := "No approval is required and the checks on this commit passed."
	if required > 0 {
		note = "The required approvals are in and the checks on this commit passed."
	}
	return changeStatus{
		Key: "ready", Label: "Ready to merge", Icon: "circle-check", Note: note,
	}
}

// branchName keeps a note readable when a fixture or an old record names no base.
func branchName(base string) string {
	if base == "" {
		return "its base branch"
	}
	return base
}

// decorateChangeStatuses fills the Status of every row. It is called once per
// page, after the approval counts are known and before the template runs.
func (w *Web) decorateChangeStatuses(m *repo.Meta, rows []requestRow) {
	if len(rows) == 0 {
		return
	}
	open := false
	for _, row := range rows {
		if row.State == "open" {
			open = true
			break
		}
	}
	held := map[string]string{}
	if open {
		held = w.heldContributorHeads(m)
	}
	checksByHead := w.changeChecks(m, rows)
	for i := range rows {
		row := &rows[i]
		checks := checksByHead[row.Head]
		ciHeld, conflictBase := "", ""
		if row.State == "open" {
			ciHeld = held[row.Head]
			// A conflict only changes the answer for a change that would
			// otherwise read as approved, so the merge is asked for that row and
			// no other. A page of rows waiting for review costs no merges.
			if ciHeld == "" && !checks.Failed && !checks.Pending && row.Current >= row.Required {
				conflictBase = w.changeConflictBase(m, *row)
			}
		}
		row.Status = changeStatusFor(row.State, row.Base, row.Current, row.Required, checks, ciHeld, conflictBase)
		if row.State == "open" && (row.Status.Key == "ready" || row.Status.Key == "review") {
			if acl, err := m.ACL(); err == nil && acl != nil {
				row.Status = w.refineChangeStatus(m, acl, row.Status, *row)
			}
		}
	}
}

// refineChangeStatus adds the policy gates that turn an otherwise ready change
// into a wait for review. The list and the detail panel both call it so they
// cannot promise a merge the other refuses.
func (w *Web) refineChangeStatus(m *repo.Meta, acl *access.ACL, status changeStatus, row requestRow) changeStatus {
	if status.Key != "ready" && status.Key != "review" {
		return status
	}
	switch {
	case status.Key == "ready" && len(acl.PathRules) > 0 && w.pathPolicyBlocks(m, acl, row):
		return changeStatus{
			Key: "review", Label: "Waiting for path review", Icon: "circle-dot",
			Note: "Path merge rules require additional approvals for files this change touches.",
		}
	case acl.IsProtected("refs/heads/"+row.Base) && w.changesRequestedBlock(m, row):
		return changeStatus{
			Key: "review", Label: "Changes requested", Icon: "circle-dot",
			Note: "A reviewer requested changes on this head. Address them and submit a new review.",
		}
	case status.Key == "ready" && acl.RequiresResolvedFindings() && acl.IsProtected("refs/heads/"+row.Base) &&
		w.openFindingsBlock(m, row):
		return changeStatus{
			Key: "review", Label: "Waiting for review", Icon: "circle-dot",
			Note: "Unresolved review threads must be resolved before merging.",
		}
	}
	return status
}

// changesRequestedBlock asks whether a reviewer's latest decision on the current
// target requests changes. The merge gate enforces this independently of the
// review-thread setting.
func (w *Web) changesRequestedBlock(m *repo.Meta, row requestRow) bool {
	req, found, err := metadata.LoadRequestAt(m.Git(), metadata.Ref, row.ID)
	if err != nil || !found || req.Head != row.Head || req.Base != row.Base {
		return false
	}
	return len(req.ActiveChangesRequested()) > 0
}

// openFindingsBlock asks whether a ready-looking row is still held by open
// findings under the repository merge gate. It loads only the one request and
// only after approvals, checks, conflicts, and path rules already pass.
func (w *Web) openFindingsBlock(m *repo.Meta, row requestRow) bool {
	req, found, err := metadata.LoadRequestAt(m.Git(), metadata.Ref, row.ID)
	if err != nil || !found || req.Head != row.Head || req.Base != row.Base {
		return false
	}
	return len(req.OpenReviewThreads()) > 0
}

// pathPolicyBlocks asks the path rules whether a change that already satisfies
// the ordinary review count still needs path-specific approvals. It loads the
// one request only when a repository has path rules and a row would otherwise
// read as ready; the list must not promise a merge the detail page will refuse.
func (w *Web) pathPolicyBlocks(m *repo.Meta, acl *access.ACL, row requestRow) bool {
	req, found, err := metadata.LoadRequestAt(m.Git(), metadata.Ref, row.ID)
	if err != nil || !found || req.Head != row.Head || req.Base != row.Base {
		return false
	}
	tip, err := m.Git().RevParse("refs/heads/" + row.Base)
	if err != nil || tip == "" {
		return false
	}
	base, err := m.Git().MergeBase(tip, req.Head)
	if err != nil || base == "" {
		base = tip
	}
	reqs, err := (landing.Gate{Repo: m.Git(), ACL: acl}).PathRequirements(req, req.Head, base)
	if err != nil {
		return false
	}
	for _, r := range reqs {
		if !r.Satisfied {
			return true
		}
	}
	return false
}

// changeChecks reads the newest run per job for every head on the page in one
// query. A retried job's newest attempt is the one that counts, which is what the
// store returns.
func (w *Web) changeChecks(m *repo.Meta, rows []requestRow) map[string]changeChecks {
	out := map[string]changeChecks{}
	if w.Runs == nil {
		return out
	}
	shas := make([]string, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		if row.Head == "" || seen[row.Head] {
			continue
		}
		seen[row.Head] = true
		shas = append(shas, row.Head)
	}
	bySHA, err := w.Runs.ForSHAs(m.Name, shas)
	if err != nil {
		return out
	}
	for sha, byKey := range bySHA {
		var checks changeChecks
		for _, run := range byKey {
			checks.observe(run.Status)
		}
		out[sha] = checks
	}
	return out
}

// heldContributorHeads names the contributor branch behind each head whose CI is
// still waiting for a maintainer. One ref listing answers for the whole page, and
// the first branch at a tip decides, which is the rule the change page uses.
func (w *Web) heldContributorHeads(m *repo.Meta) map[string]string {
	held := map[string]string{}
	if w.Runs == nil {
		return held
	}
	refs, err := m.Git().ListRefs("refs/heads/")
	if err != nil {
		return held
	}
	names := make([]string, 0, len(refs))
	for ref := range refs {
		names = append(names, ref)
	}
	sort.Strings(names)
	for _, ref := range names {
		if _, ok := access.ContributorRefName(ref); !ok {
			continue
		}
		head := refs[ref]
		if _, seen := held[head]; seen {
			continue
		}
		if allowed, err := w.Runs.CIAllowed(m.Name, ref, head); err == nil && !allowed {
			held[head] = strings.TrimPrefix(ref, "refs/heads/")
		}
	}
	return held
}

// changeConflictBase returns the base branch when this change no longer merges
// into it, and "" when it does or when the question cannot be answered. The
// change list and the detail panel both use it as their one conflict check.
func (w *Web) changeConflictBase(m *repo.Meta, row requestRow) string {
	if row.Base == "" || row.Head == "" {
		return ""
	}
	baseTip, err := m.Git().RevParse("refs/heads/" + row.Base)
	if err != nil || baseTip == "" {
		return ""
	}
	_, conflicts, err := m.Git().MergeTree(baseTip, row.Head)
	if err != nil || len(conflicts) == 0 {
		return ""
	}
	return row.Base
}
