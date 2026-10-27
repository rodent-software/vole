package web

// Run logs. A log is an object the runner uploaded and named, one per attempt (see
// runs.Store.RecordLog), so it is served from the content-addressed store and never
// assembled or held as text here. A run whose log could not be stored, or one
// recorded by a build from before logs became per-attempt objects, has none. Either
// way it is plain text: a log is not markup and must never be rendered as any.

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/metadata"
)

// RunLog serves GET /r/<name>/runs/<id>/log.
//
// The response is the runner's archived text, streamed from the object store rather
// than read into the page. ?attempt=N opens one attempt and ?step=N opens one step's
// byte range inside that attempt, which is what lets the page show a step log without
// downloading the whole build. http.ServeContent adds Range support, so a huge log can
// be resumed or partially fetched.
func (w *Web) RunLog(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil {
		w.notFound(rw, r)
		return
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != m.Name {
		w.notFound(rw, r)
		return
	}

	// ?attempt=N opens one attempt; the default is the newest, which is the one a
	// reader wants unless the job was killed partway through.
	logs, err := w.Runs.AttemptLogs(run.ID)
	if err != nil {
		w.Logger("run log %s: attempts: %v", run.ID, err)
	}
	wantAttempt := 0
	if v := r.URL.Query().Get("attempt"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			w.notFound(rw, r)
			return
		}
		wantAttempt = n
	}
	oid, attempt := "", 0
	if wantAttempt != 0 {
		for _, l := range logs {
			if l.Attempt == wantAttempt {
				oid, attempt = l.OID, l.Attempt
			}
		}
		if oid == "" {
			w.notFound(rw, r)
			return
		}
	} else if len(logs) > 0 {
		last := logs[len(logs)-1]
		oid, attempt = last.OID, last.Attempt
	} else if run.LogOID != "" {
		// Rows written before run_logs still name a single archived object.
		oid, attempt = run.LogOID, run.Attempts
	}

	var source io.ReaderAt
	var size int64
	if oid != "" {
		if w.LFS == nil {
			w.notFound(rw, r)
			return
		}
		f, n, err := w.LFS.Open(m.Name, oid)
		if err != nil {
			w.Logger("run log %s: read object: %v", run.ID, err)
			w.serverError(rw, r, "log object is missing from the store: "+err.Error())
			return
		}
		defer f.Close()
		source, size = f, n
	} else if run.Log != "" {
		// The queue kept a copy before logs were archived as objects. It is still
		// the runner's bytes, so serve them rather than pretending the log is gone.
		source, size = strings.NewReader(run.Log), int64(len(run.Log))
	} else {
		w.notFound(rw, r)
		return
	}

	offset, length := int64(0), size
	if v := r.URL.Query().Get("step"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || attempt == 0 {
			w.notFound(rw, r)
			return
		}
		rec, err := runs.RecordAt(m.Git(), metadata.Ref, run.ID, attempt)
		if err != nil || rec == nil || n > len(rec.Steps) {
			w.notFound(rw, r)
			return
		}
		step := rec.Steps[n-1]
		if step.LogSize <= 0 || step.LogOffset < 0 || step.LogOffset+step.LogSize > size {
			w.notFound(rw, r)
			return
		}
		offset, length = step.LogOffset, step.LogSize
	}

	rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	mod := run.Finished
	if mod.IsZero() {
		mod = run.Created
	}
	http.ServeContent(rw, r, "log", mod, io.NewSectionReader(source, offset, length))
}

// runStepView is one row of the run page's step table. A record carries the steps
// that actually ran; the definitions pinned on the run fill in the ones that did not,
// so a failed build still shows the rest of the plan.
type runStepView struct {
	Number   int
	Name     string
	Status   string
	Label    string
	Duration time.Duration
	LogURL   string
}

func runSteps(run *runs.Run, rec *runs.Record, repo string) []runStepView {
	var out []runStepView
	if rec != nil {
		for i := range rec.Steps {
			step := rec.Steps[i]
			status, label := "success", "ok"
			if step.Exit != 0 {
				status, label = "failed", fmt.Sprintf("exit %d", step.Exit)
			}
			v := runStepView{
				Number: i + 1, Name: step.Name, Status: status,
				Label: label, Duration: step.Duration(),
			}
			if rec.Log != nil && step.LogSize > 0 {
				v.LogURL = fmt.Sprintf("/r/%s/runs/%s/log?step=%d", repo, run.ID, i+1)
			}
			out = append(out, v)
		}
		for i := len(rec.Steps); i < len(run.Steps); i++ {
			label := "not run"
			if run.Status == runs.StatusRunning {
				label = "pending"
			}
			out = append(out, runStepView{
				Number: i + 1, Name: run.Steps[i].Name, Status: "canceled", Label: label,
			})
		}
		return out
	}
	for i := range run.Steps {
		status, label := "canceled", "not reported"
		switch run.Status {
		case runs.StatusQueued:
			status, label = "queued", "queued"
		case runs.StatusRunning:
			status, label = "running", "running"
		case runs.StatusCanceled:
			status, label = "canceled", "not run"
		}
		out = append(out, runStepView{
			Number: i + 1, Name: run.Steps[i].Name, Status: status, Label: label,
		})
	}
	return out
}

// RunPage shows one run: what it ran, how it ended, its log and the files it
// published. The run page is the home an artifact needs — a download with no
// description of the build that produced it is a file with no provenance.
func (w *Web) RunPage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil {
		w.notFound(rw, r)
		return
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != m.Name {
		w.notFound(rw, r)
		return
	}
	arts, err := w.Runs.Artifacts(run.ID)
	if err != nil {
		w.Logger("run page %s: artifacts: %v", run.ID, err)
	}
	// One log per attempt: a job that killed two runners has three, and the one
	// somebody wants is usually the attempt that died.
	logs, err := w.Runs.AttemptLogs(run.ID)
	if err != nil {
		w.Logger("run page %s: logs: %v", run.ID, err)
	}
	// Who signed this result. The attestation names the party that did the work, not
	// the instance: a result the server wrote could only restate the row.
	att, err := w.Runs.Attestation(run.ID)
	if err != nil {
		w.Logger("run page %s: attestation: %v", run.ID, err)
	}
	signer := ""
	if att != nil {
		signer = w.who(att.Signer)
	}
	// The record is where the step timings and per-step log ranges live. Reading it
	// here is deliberate: a run page is one page, not a list, and the queue row does
	// not need a second derived table just to describe an attempt.
	rec, recErr := runs.ReadRecord(m.Git(), metadata.Ref, run.ID)
	if recErr != nil {
		w.Logger("run page %s: record: %v", run.ID, recErr)
	}
	// Whether this result counts as a check, by the same rule the gate applies. The
	// page is where somebody asks why a green run is not gating a branch, so the
	// answer belongs here rather than only in a refusal at push time.
	counts, countsWhy := false, ""
	ac, aclErr := m.ACL()
	if aclErr != nil {
		w.Logger("run page %s: acl: %v", run.ID, aclErr)
	}
	if run.Status != runs.StatusSuccess {
		countsWhy = "only a successful run counts as a check"
	} else if att == nil {
		// A finished run always has a record — the gate refuses a finish without one — so
		// this is a row that lost its evidence, not a weak result.
		countsWhy = "this run has no record of who reported it, so it cannot count as a check"
	} else if ac != nil && !ac.CanReport(att.Signer) {
		countsWhy = signer + " is not a runner for this repository, so this result does not count as a check"
	} else {
		counts = true
	}
	canManage := false
	if pr := w.principal(r); pr != nil && ac != nil {
		canManage = ac.CanTriage(pr.account.Name)
	}
	// Total time is from the first lease to the runner's own finish when a record
	// exists, rather than to the moment the server closed the lease after the push.
	end := run.Finished
	if rec != nil && !rec.Finished.IsZero() {
		end = rec.Finished
	}
	if end.IsZero() && !run.Started.IsZero() {
		end = time.Now().UTC()
	}
	var took time.Duration
	if !run.Started.IsZero() && !end.IsZero() && end.After(run.Started) {
		took = end.Sub(run.Started)
	}
	logBytes := int64(len(run.Log))
	if len(logs) > 0 {
		logBytes = logs[len(logs)-1].Size
	}
	w.render(rw, "run", struct {
		Page
		Name        string
		Run         *runs.Run
		Steps       []runStepView
		Duration    time.Duration
		Wait        time.Duration
		LogBytes    int64
		Artifacts   []runs.Artifact
		Logs        []runs.LogRef
		HasLog      bool
		Attestation *runs.Attestation
		Signer      string
		Counts      bool
		CountsWhy   string
		CanCancel   bool
		CanRerun    bool
	}{
		Page:        w.page(r, m.Name+" · run "+run.Job),
		Name:        m.Name,
		Run:         run,
		Steps:       runSteps(run, rec, m.Name),
		Duration:    took,
		Wait:        run.Wait(),
		LogBytes:    logBytes,
		Artifacts:   arts,
		Logs:        logs,
		HasLog:      run.LogOID != "" || run.Log != "",
		Attestation: att,
		Signer:      signer,
		Counts:      counts,
		CountsWhy:   countsWhy,
		CanCancel:   canManage && run.Status == runs.StatusQueued,
		CanRerun:    canManage && run.Status != runs.StatusQueued && run.Status != runs.StatusRunning,
	}, 0)
}

// RunArtifact serves one of a run's published files. The bytes are already in the
// store, so nothing is copied to serve them; the object id is the validator and the
// disposition is always an attachment.
func (w *Web) RunArtifact(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil || w.LFS == nil {
		w.notFound(rw, r)
		return
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != m.Name {
		w.notFound(rw, r)
		return
	}
	arts, err := w.Runs.Artifacts(run.ID)
	if err != nil {
		w.serverError(rw, r, "cannot read this run: "+err.Error())
		return
	}
	name := r.PathValue("artifact")
	var art *runs.Artifact
	for i := range arts {
		if arts[i].Name == name {
			art = &arts[i]
			break
		}
	}
	if art == nil {
		w.notFound(rw, r)
		return
	}
	f, _, err := w.LFS.Open(m.Name, art.OID)
	if err != nil {
		w.Logger("run artifact %s/%s: %v", run.ID, name, err)
		w.notFound(rw, r)
		return
	}
	defer f.Close()

	rw.Header().Set("ETag", `"`+art.OID+`"`)
	rw.Header().Set("Content-Type", artifactType(name))
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	rw.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", releaseSafe(name)))
	rw.Header().Set("Cache-Control", "public, max-age=300")
	http.ServeContent(rw, r, releaseSafe(name), time.Time{}, f)
}

// RunsPage lists a repository's recent jobs. It is the history a run page cannot
// give you: the queue row is the only place a build that never produced a
// record is visible, so the list includes queued and running work too.
func (w *Web) RunsPage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil {
		w.notFound(rw, r)
		return
	}
	all, err := w.Runs.Recent(m.Name, 100)
	if err != nil {
		w.Logger("runs page %s: %v", m.Name, err)
		w.serverError(rw, r, "cannot read the queue: "+err.Error())
		return
	}
	state := r.URL.Query().Get("state")
	var shown []*runs.Run
	var counts struct{ Success, Failed, Running, Queued int }
	for _, run := range all {
		switch run.Status {
		case runs.StatusSuccess:
			counts.Success++
		case runs.StatusFailed:
			counts.Failed++
		case runs.StatusRunning:
			counts.Running++
		case runs.StatusQueued:
			counts.Queued++
		}
		if state == "" || run.Status == state {
			shown = append(shown, run)
		}
	}
	w.render(rw, "runs", struct {
		Page
		Name    string
		Runs    []*runs.Run
		State   string
		Success int
		Failed  int
		Running int
		Queued  int
		Total   int
	}{
		Page: w.page(r, m.Name+" · runs"), Name: m.Name, Runs: shown, State: state,
		Success: counts.Success, Failed: counts.Failed, Running: counts.Running,
		Queued: counts.Queued, Total: len(all),
	}, 0)
}
