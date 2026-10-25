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
	"time"

	"github.com/rodent-software/vole/ci/runs"
)

// RunLog serves GET /r/<name>/runs/<id>/log.
func (w *Web) RunLog(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil {
		http.NotFound(rw, r)
		return
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != m.Name {
		http.NotFound(rw, r)
		return
	}

	// ?attempt=N opens one attempt; the default is the newest, which is the one a
	// reader wants unless the job was killed partway through.
	logs, err := w.Runs.AttemptLogs(run.ID)
	if err != nil {
		w.Logger("run log %s: attempts: %v", run.ID, err)
	}
	oid := run.LogOID
	if v := r.URL.Query().Get("attempt"); v != "" {
		want := 0
		fmt.Sscanf(v, "%d", &want)
		oid = ""
		for _, l := range logs {
			if l.Attempt == want {
				oid = l.OID
			}
		}
		if oid == "" {
			http.NotFound(rw, r)
			return
		}
	}

	text := run.Log
	if oid != "" && w.LFS != nil {
		f, _, err := w.LFS.Open(m.Name, oid)
		if err != nil {
			w.Logger("run log %s: read object: %v", run.ID, err)
			http.Error(rw, "vole: log object is missing from the store", http.StatusInternalServerError)
			return
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 1<<20))
		if err != nil {
			w.Logger("run log %s: %v", run.ID, err)
			http.Error(rw, "vole: cannot read the log", http.StatusInternalServerError)
			return
		}
		text = string(b)
	}

	rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	io.WriteString(rw, text)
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
		http.NotFound(rw, r)
		return
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != m.Name {
		http.NotFound(rw, r)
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
		signer = att.Signer
		if w.Ident != nil {
			if name := w.Ident.Label(att.Signer); name != "" {
				signer = name
			}
		}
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
	w.render(rw, "run", struct {
		Page
		Name        string
		Run         *runs.Run
		Artifacts   []runs.Artifact
		Logs        []runs.LogRef
		HasLog      bool
		Attestation *runs.Attestation
		Signer      string
		Counts      bool
		CountsWhy   string
	}{
		Page:        w.page(r, m.Name+" · run "+run.Job),
		Name:        m.Name,
		Run:         run,
		Artifacts:   arts,
		Logs:        logs,
		HasLog:      run.LogOID != "" || run.Log != "",
		Attestation: att,
		Signer:      signer,
		Counts:      counts,
		CountsWhy:   countsWhy,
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
		http.NotFound(rw, r)
		return
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != m.Name {
		http.NotFound(rw, r)
		return
	}
	arts, err := w.Runs.Artifacts(run.ID)
	if err != nil {
		http.Error(rw, "vole: cannot read this run", http.StatusInternalServerError)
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
		http.NotFound(rw, r)
		return
	}
	f, _, err := w.LFS.Open(m.Name, art.OID)
	if err != nil {
		w.Logger("run artifact %s/%s: %v", run.ID, name, err)
		http.NotFound(rw, r)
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
		http.Error(rw, "vole: cannot read the queue", http.StatusInternalServerError)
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
	contributorBranches, canAllowCI := w.contributorBranchState(r, m)
	w.render(rw, "runs", struct {
		Page
		Name                string
		Runs                []*runs.Run
		State               string
		Success             int
		Failed              int
		Running             int
		Queued              int
		Total               int
		ContributorBranches []string
		CanAllowCI          bool
	}{
		Page: w.page(r, m.Name+" · runs"), Name: m.Name, Runs: shown, State: state,
		Success: counts.Success, Failed: counts.Failed, Running: counts.Running,
		Queued: counts.Queued, Total: len(all),
		ContributorBranches: contributorBranches, CanAllowCI: canAllowCI,
	}, 0)
}
