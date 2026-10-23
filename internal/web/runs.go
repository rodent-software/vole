package web

// Run logs. A finished run's log is a content-addressed object in the LFS store
// (see runs.Store.SetLogOID), so it is served from there rather than from a text
// column; a run that is still going, or whose archiving failed, is served from
// the queue. Either way it is plain text: a log is not markup and must never be
// rendered as any.

import (
	"io"
	"net/http"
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
