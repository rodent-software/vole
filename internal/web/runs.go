package web

// Run logs. A finished run's log is a content-addressed object in the LFS store
// (see runs.Store.SetLogOID), so it is served from there rather than from a text
// column; a run that is still going, or whose archiving failed, is served from
// the queue. Either way it is plain text: a log is not markup and must never be
// rendered as any.

import (
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/rodent-software/vole/internal/runs"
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

	text := run.Log
	if run.LogOID != "" && w.LFS != nil {
		f, _, err := w.LFS.Open(run.LogOID)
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
	w.render(rw, "run", struct {
		Page
		Name      string
		Run       *runs.Run
		Artifacts []runs.Artifact
		HasLog    bool
	}{
		Page:      w.base(m.Name + " · run " + run.Job),
		Name:      m.Name,
		Run:       run,
		Artifacts: arts,
		HasLog:    run.LogOID != "" || run.Log != "",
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
	f, _, err := w.LFS.Open(art.OID)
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
