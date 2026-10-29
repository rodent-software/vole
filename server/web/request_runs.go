package web

// The Runs tab shows the workflow results recorded for the commit under review.
// It is the same queue history as the repository Runs page, narrowed to the
// change's head so a reviewer does not have to search for the matching commits.

import (
	"net/http"
	"sort"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/metadata"
)

type requestRunsView struct {
	requestSidebarView
	requestLandingView
	Tab  string
	Runs []*runs.Run
}

// RequestRuns serves the Runs tab for one change.
func (w *Web) RequestRuns(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	req, err := metadata.GetRequest(m.Git(), r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}

	var results []*runs.Run
	if w.Runs != nil && req.Head != "" {
		if byKey, err := w.Runs.ForSHA(m.Name, req.Head); err == nil {
			results = make([]*runs.Run, 0, len(byKey))
			for _, run := range byKey {
				results = append(results, run)
			}
			sort.Slice(results, func(i, j int) bool {
				if results[i].Workflow != results[j].Workflow {
					return results[i].Workflow < results[j].Workflow
				}
				return results[i].Job < results[j].Job
			})
		} else {
			w.Logger("request runs %s: %v", req.ID, err)
		}
	}
	files, _, alreadyMerged := w.requestDiff(m, req)

	w.render(rw, "request_runs", requestRunsView{
		requestSidebarView: w.requestSidebar(r, m, req, m.Name+" · "+req.Title+" · runs", ""),
		requestLandingView: w.landingFrom(m, req, files, alreadyMerged),
		Tab:                "runs",
		Runs:               results,
	}, 0)
}
