package web

// CI actions on one run: cancel it while it waits, ask a running job to stop, or
// enqueue the same pinned job again. A running job is stopped by its runner at the
// next heartbeat; the queue cannot kill a process it does not own, but it can say
// that a maintainer asked.

import (
	"net/http"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/forge/repo"
)

func (w *Web) runAction(rw http.ResponseWriter, r *http.Request) (*repo.Meta, *runs.Run, string, bool) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return nil, nil, "", false
	}
	if w.Runs == nil {
		w.notFound(rw, r)
		return nil, nil, "", false
	}
	// Managing a run is the maintainer capability, not triage of one item.
	if !canMaintain(ctx.ACL, ctx.Name) {
		w.refuse(rw, r, "only a maintainer or admin may manage CI")
		return nil, nil, "", false
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != ctx.Repo.Name {
		w.notFound(rw, r)
		return nil, nil, "", false
	}
	return ctx.Repo, run, ctx.Name, true
}

func (w *Web) CancelRun(rw http.ResponseWriter, r *http.Request) {
	m, run, accountID, ok := w.runAction(rw, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	var canceled bool
	var err error
	switch run.Status {
	case runs.StatusQueued:
		// Waiting work is retired outright: no runner has it, so nothing needs to be
		// asked to stop.
		canceled, err = w.Runs.CancelQueued(run.ID, m.Name, accountID, now)
	case runs.StatusRunning:
		// The runner holds the lease and learns about this on its next heartbeat. The
		// run is not canceled yet: it becomes canceled when the attempt comes back.
		canceled, err = w.Runs.CancelRunning(run.ID, m.Name, accountID, now)
	default:
		http.Error(rw, "only a queued or running run can be canceled", http.StatusBadRequest)
		return
	}
	if err != nil {
		w.serverError(rw, r, "cannot cancel the run: "+err.Error())
		return
	}
	if !canceled {
		http.Error(rw, "this run has already finished; nothing was canceled", http.StatusBadRequest)
		return
	}
	w.audit("web.run.cancel", accountID, m.Name, run.ID)
	http.Redirect(rw, r, "/r/"+m.Name+"/runs/"+run.ID, http.StatusSeeOther)
}

func (w *Web) Rerun(rw http.ResponseWriter, r *http.Request) {
	m, run, accountID, ok := w.runAction(rw, r)
	if !ok {
		return
	}
	if run.Status == runs.StatusQueued || run.Status == runs.StatusRunning {
		http.Error(rw, "this run has not finished yet", http.StatusBadRequest)
		return
	}
	queued, err := w.Runs.Requeue(run.ID, m.Name, time.Now().UTC())
	if err != nil {
		w.serverError(rw, r, "cannot queue the run: "+err.Error())
		return
	}
	if !queued {
		http.Error(rw, "only a finished run can be rerun", http.StatusBadRequest)
		return
	}
	w.audit("web.run.rerun", accountID, m.Name, run.ID)
	http.Redirect(rw, r, "/r/"+m.Name+"/runs/"+run.ID, http.StatusSeeOther)
}
